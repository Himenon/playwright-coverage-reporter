// Package testutil provides assertion helpers so test bodies contain no branching.
package testutil

import (
	"reflect"
	"strings"
	"testing"
)

// NoError fails the test immediately when err is not nil.
func NoError(t *testing.T, err error, what string) {
	t.Helper()
	if err != nil {
		t.Fatalf("%s: unexpected failure: %v", what, err)
	}
}

// IsError fails the test when err is nil.
func IsError(t *testing.T, err error, what string) {
	t.Helper()
	if err == nil {
		t.Fatalf("%s: expected a failure but got none", what)
	}
}

// Equal fails the test when got and want differ.
func Equal[T comparable](t *testing.T, got, want T, what string) {
	t.Helper()
	if got != want {
		t.Fatalf("%s: got %v, want %v", what, got, want)
	}
}

// DeepEqual fails the test when got and want differ structurally.
func DeepEqual(t *testing.T, got, want any, what string) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("%s:\n got  %#v\n want %#v", what, got, want)
	}
}

// Contains fails the test when s does not contain substr.
func Contains(t *testing.T, s, substr, what string) {
	t.Helper()
	if !strings.Contains(s, substr) {
		t.Fatalf("%s: %q does not contain %q", what, s, substr)
	}
}

// NotContains fails the test when s contains substr.
func NotContains(t *testing.T, s, substr, what string) {
	t.Helper()
	if strings.Contains(s, substr) {
		t.Fatalf("%s: %q must not contain %q", what, s, substr)
	}
}
