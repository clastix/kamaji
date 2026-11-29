// Copyright 2022 Clastix Labs
// SPDX-License-Identifier: Apache-2.0

package v1alpha1

import (
	"encoding/json"
	"testing"

	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
)

func TestJSONPatchesToJSONEscapesStrings(t *testing.T) {
	paths := []string{
		"/spec/plain",
		`/spec/quote"and\backslash`,
		"/spec/new\nline\rand\ttab",
		"/spec/nul\x00bell\x07esc\x1bunit\x1f",
		"/spec/del\x7fand utf-8 ü",
	}

	for _, path := range paths {
		patches := JSONPatches{{
			Op:    "add",
			Path:  path,
			From:  path,
			Value: &apiextensionsv1.JSON{Raw: []byte(`"v"`)},
		}}

		out, err := patches.ToJSON()
		if err != nil {
			t.Fatalf("ToJSON(%q): %v", path, err)
		}

		var decoded []map[string]any
		if err := json.Unmarshal(out, &decoded); err != nil {
			t.Fatalf("ToJSON(%q) produced invalid JSON %q: %v", path, out, err)
		}

		if got := decoded[0]["path"]; got != path {
			t.Errorf("path round trip: got %q, want %q", got, path)
		}

		if got := decoded[0]["from"]; got != path {
			t.Errorf("from round trip: got %q, want %q", got, path)
		}
	}
}
