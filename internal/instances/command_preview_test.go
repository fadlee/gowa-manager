package instances

import (
	"reflect"
	"testing"
)

func TestCommandPreviewWithoutDraftListsSavedArgsMasked(t *testing.T) {
	port := 8011
	instance := Instance{
		Key:    "ABC12345",
		Port:   &port,
		Config: `{"args":["rest","--port=PORT"],"flags":{"basicAuth":[{"username":"admin","password":"secret"}],"webhookSecret":"hook-secret","basePath":"/app/ABC12345"}}`,
	}

	got := CommandPreview(instance, nil)

	want := []CommandPreviewLine{
		{Arg: "rest"},
		{Arg: "--port=8011"},
		{Arg: "--basic-auth=admin:" + maskedValue},
		{Arg: "--base-path=/app/ABC12345"},
		{Arg: "--webhook-secret=" + maskedValue},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("CommandPreview = %#v, want %#v", got, want)
	}
}

func TestCommandPreviewMarksDraftChanges(t *testing.T) {
	instance := Instance{
		Key:    "ABC12345",
		Config: `{"args":["rest","--port=PORT"],"flags":{"webhookSecret":"old","debug":true,"basePath":"/app/ABC12345"}}`,
	}
	// The draft also tries to move the base path, which Update overrides.
	draft := `{"args":["rest","--port=PORT"],"flags":{"webhookSecret":"new","webhookEvents":["message"],"basePath":"/elsewhere"}}`

	got := CommandPreview(instance, &draft)

	want := []CommandPreviewLine{
		{Arg: "rest"},
		{Arg: "--port=PORT"},
		{Arg: "--base-path=/app/ABC12345"},
		{Arg: "--webhook-secret=" + maskedValue, Change: "added"},
		{Arg: "--webhook-events=message", Change: "added"},
		{Arg: "--debug=true", Change: "removed"},
		{Arg: "--webhook-secret=" + maskedValue, Change: "removed"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("CommandPreview = %#v, want %#v", got, want)
	}
}

func TestMaskSecretArgLeavesOtherArgs(t *testing.T) {
	cases := map[string]string{
		"--basic-auth=nocolon":           "--basic-auth=" + maskedValue,
		"--basic-auth=user:pa:ss":        "--basic-auth=user:" + maskedValue,
		"--webhook=https://example.com/": "--webhook=https://example.com/",
	}
	for arg, want := range cases {
		if got := maskSecretArg(arg); got != want {
			t.Errorf("maskSecretArg(%q) = %q, want %q", arg, got, want)
		}
	}
}
