// Copyright 2022 Clastix Labs
// SPDX-License-Identifier: Apache-2.0

package datastore

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/nats-io/nats.go"

	kamajiv1alpha1 "github.com/clastix/kamaji/api/v1alpha1"
)

// kine (>= v0.14.10) creates the bucket on every start, which NATS accepts only when an
// existing one has the same configuration: these values must match the kine defaults.
const (
	natsBucketDescription = "Holds kine key/values"
	natsBucketHistory     = 10
)

// NATSConnection represents a connection to a NATS KV store.
type NATSConnection struct {
	js     nats.JetStreamContext
	conn   *nats.Conn
	config ConnectionConfig
}

// NewNATSConnection initializes a connection to NATS and sets up the KV store.
func NewNATSConnection(config ConnectionConfig) (*NATSConnection, error) {
	var endpoints string

	if len(config.Endpoints) > 1 {
		// comma separated list of endpoints
		ep := make([]string, 0, len(config.Endpoints))
		for _, e := range config.Endpoints {
			ep = append(ep, fmt.Sprintf("nats://%s", e.String()))
		}

		endpoints = strings.Join(ep, ",")
	} else {
		endpoints = fmt.Sprintf("nats://%s", config.Endpoints[0].String())
	}

	var conn *nats.Conn
	var err error
	var natsOpts []nats.Option

	if config.TLSConfig != nil {
		natsOpts = append(natsOpts, nats.Secure(config.TLSConfig))
	}

	if config.User != "" && config.Password != "" {
		natsOpts = append(natsOpts, nats.UserInfo(config.User, config.Password))
	}

	conn, err = nats.Connect(endpoints, natsOpts...)
	if err != nil {
		return nil, err
	}

	js, err := conn.JetStream()
	if err != nil {
		return nil, err
	}

	return &NATSConnection{
		js:     js,
		conn:   conn,
		config: config,
	}, nil
}

func (nc *NATSConnection) CreateUser(_ context.Context, _, _ string) error {
	return nil
}

func (nc *NATSConnection) UpdateUser(_ context.Context, _, _ string) error {
	return nil
}

func (nc *NATSConnection) CreateDB(_ context.Context, dbName string) error {
	_, err := nc.js.CreateKeyValue(&nats.KeyValueConfig{
		Bucket:      dbName,
		Description: natsBucketDescription,
		History:     natsBucketHistory,
	})
	if err != nil {
		return fmt.Errorf("unable to create the datastore: %w", err)
	}

	return nil
}

// AlignDB updates a bucket created by an older Kamaji version to the configuration kine expects.
func (nc *NATSConnection) AlignDB(_ context.Context, dbName string) error {
	// KV_ is the prefix NATS uses for the stream backing a bucket: the client has no
	// function to update a bucket.
	info, err := nc.js.StreamInfo("KV_" + dbName)
	if err != nil {
		return fmt.Errorf("unable to retrieve the bucket configuration: %w", err)
	}

	config := info.Config
	if config.Description == natsBucketDescription && config.MaxMsgsPerSubject == natsBucketHistory {
		return nil
	}

	config.Description = natsBucketDescription
	config.MaxMsgsPerSubject = natsBucketHistory

	if _, err = nc.js.UpdateStream(&config); err != nil {
		return fmt.Errorf("unable to update the bucket configuration: %w", err)
	}

	return nil
}

func (nc *NATSConnection) GrantPrivileges(_ context.Context, _, _ string) error {
	return nil
}

func (nc *NATSConnection) UserExists(_ context.Context, _ string) (bool, error) {
	return true, nil
}

func (nc *NATSConnection) DBExists(_ context.Context, dbName string) (bool, error) {
	_, err := nc.js.KeyValue(dbName)
	if err != nil {
		if errors.Is(err, nats.ErrBucketNotFound) {
			return false, nil
		}

		return false, err
	}

	return true, nil
}

func (nc *NATSConnection) GrantPrivilegesExists(_ context.Context, _, _ string) (bool, error) {
	return true, nil
}

func (nc *NATSConnection) DeleteUser(_ context.Context, _ string) error {
	return nil
}

func (nc *NATSConnection) DeleteDB(_ context.Context, dbName string) error {
	err := nc.js.DeleteKeyValue(dbName)

	return err
}

func (nc *NATSConnection) RevokePrivileges(_ context.Context, _, _ string) error {
	return nil
}

func (nc *NATSConnection) GetConnectionString() string {
	return nc.config.Endpoints[0].String()
}

func (nc *NATSConnection) Close() error {
	return nc.conn.Drain()
}

func (nc *NATSConnection) Check(_ context.Context) error {
	status := nc.conn.Status()

	if status != nats.CONNECTED {
		return errors.New("connection to NATS is not established")
	}

	return nil
}

func (nc *NATSConnection) Driver() string {
	return string(kamajiv1alpha1.KineNatsDriver)
}

func (nc *NATSConnection) GetConfig() ConnectionConfig {
	return nc.config
}

func (nc *NATSConnection) Migrate(ctx context.Context, tcp kamajiv1alpha1.TenantControlPlane, target Connection) error {
	targetClient := target.(*NATSConnection) //nolint:forcetypeassert
	dbName := tcp.Status.Storage.Setup.Schema

	if err := target.Check(ctx); err != nil {
		return err
	}
	// The target bucket is missing on a first migration, or when the cleanup-prior-migration
	// annotation deleted it: create it, as the PostgreSQL and MySQL drivers do with the database.
	exists, err := target.DBExists(ctx, dbName)
	if err != nil {
		return err
	}

	if !exists {
		if err = target.CreateDB(ctx, dbName); err != nil {
			return err
		}
	}

	targetKv, err := targetClient.js.KeyValue(dbName)
	if err != nil {
		return err
	}

	sourceKv, err := nc.js.KeyValue(dbName)
	if err != nil {
		return err
	}

	// copy all keys from source to target
	keys, err := sourceKv.Keys()
	if err != nil {
		return err
	}

	for _, key := range keys {
		entry, err := sourceKv.Get(key)
		if err != nil {
			return err
		}

		_, err = targetKv.Put(key, entry.Value())
		if err != nil {
			return err
		}
	}

	return nil
}
