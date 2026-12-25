package config

import (
	"net/netip"
	"slices"
	"strings"
	"testing"
)

func env(values map[string]string) func(string) string {
	return func(key string) string { return values[key] }
}

func TestParseDefaults(t *testing.T) {
	cfg, action, err := Parse(nil, env(nil))
	if err != nil {
		t.Fatalf("Parse() error = %v", err)
	}
	if action != ActionRun {
		t.Fatalf("action = %v", action)
	}
	if cfg.Port != 3000 || cfg.AdminUsername != "" || cfg.AdminPassword != "" || cfg.DataDir != "./data" {
		t.Fatalf("unexpected config: %+v", cfg)
	}
}

func TestParseEnvironmentValues(t *testing.T) {
	cfg, _, err := Parse(nil, env(map[string]string{
		"PORT":                      "4010",
		"ADMIN_USERNAME":            "envuser",
		"ADMIN_PASSWORD":            "envpass",
		"DATA_DIR":                  "/env/data",
		"GOWA_SKIP_STARTUP_INSTALL": "1",
	}))
	if err != nil {
		t.Fatalf("Parse() error = %v", err)
	}
	if cfg.Port != 4010 || cfg.AdminUsername != "envuser" || cfg.AdminPassword != "envpass" || cfg.DataDir != "/env/data" || !cfg.SkipStartupInstall {
		t.Fatalf("unexpected config: %+v", cfg)
	}
}

func TestParseCLIPrecedenceAndShortFlags(t *testing.T) {
	cfg, _, err := Parse([]string{"-p", "5000", "-u", "cliuser", "-P", "clipass", "-d", "/cli/data"}, env(map[string]string{
		"PORT":           "4010",
		"ADMIN_USERNAME": "envuser",
		"ADMIN_PASSWORD": "envpass",
		"DATA_DIR":       "/env/data",
	}))
	if err != nil {
		t.Fatalf("Parse() error = %v", err)
	}
	if cfg.Port != 5000 || cfg.AdminUsername != "cliuser" || cfg.AdminPassword != "clipass" || cfg.DataDir != "/cli/data" {
		t.Fatalf("unexpected config: %+v", cfg)
	}
}

func TestParseLongFlags(t *testing.T) {
	cfg, _, err := Parse([]string{"--port", "5001", "--admin-username", "user", "--admin-password", "pass", "--data-dir", "data2"}, env(nil))
	if err != nil {
		t.Fatalf("Parse() error = %v", err)
	}
	if cfg.Port != 5001 || cfg.AdminUsername != "user" || cfg.AdminPassword != "pass" || cfg.DataDir != "data2" {
		t.Fatalf("unexpected config: %+v", cfg)
	}
}

func TestParseVerboseFlag(t *testing.T) {
	// CLI flag
	cfg, _, err := Parse([]string{"--verbose"}, env(nil))
	if err != nil {
		t.Fatalf("Parse() error = %v", err)
	}
	if !cfg.Verbose {
		t.Fatalf("expected Verbose=true for --verbose flag")
	}

	// Env var
	cfg, _, err = Parse(nil, env(map[string]string{"GOWA_VERBOSE": "1"}))
	if err != nil {
		t.Fatalf("Parse() error = %v", err)
	}
	if !cfg.Verbose {
		t.Fatalf("expected Verbose=true for GOWA_VERBOSE=1")
	}

	// Default off
	cfg, _, err = Parse(nil, env(nil))
	if err != nil {
		t.Fatalf("Parse() error = %v", err)
	}
	if cfg.Verbose {
		t.Fatalf("expected Verbose=false by default")
	}
}

func TestParseHelpAndVersionActions(t *testing.T) {
	for _, tc := range []struct {
		args []string
		want Action
	}{
		{[]string{"--help"}, ActionHelp},
		{[]string{"-h"}, ActionHelp},
		{[]string{"--version"}, ActionVersion},
		{[]string{"-v"}, ActionVersion},
		{[]string{"--port", "5000", "--help"}, ActionHelp},
	} {
		_, action, err := Parse(tc.args, env(nil))
		if err != nil {
			t.Fatalf("Parse(%v) error = %v", tc.args, err)
		}
		if action != tc.want {
			t.Fatalf("Parse(%v) action = %v, want %v", tc.args, action, tc.want)
		}
	}
}

func TestParseAllowsLeadingGoRunSeparator(t *testing.T) {
	_, action, err := Parse([]string{"--", "--help"}, env(nil))
	if err != nil {
		t.Fatalf("Parse() error = %v", err)
	}
	if action != ActionHelp {
		t.Fatalf("action = %v, want %v", action, ActionHelp)
	}
}

func TestParseValidationErrors(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want string
	}{
		{"missing port", []string{"--port"}, "❌ Missing value for --port"},
		{"empty username", []string{"--admin-username", ""}, "❌ Username cannot be empty"},
		{"long username", []string{"--admin-username", strings.Repeat("u", 51)}, "❌ Username cannot be longer than 50 characters"},
		{"empty password", []string{"--admin-password", ""}, "❌ Password cannot be empty"},
		{"long password", []string{"--admin-password", strings.Repeat("p", 101)}, "❌ Password cannot be longer than 100 characters"},
		{"low port", []string{"--port", "0"}, "❌ Invalid port: 0. Port must be between 1 and 65535."},
		{"high port", []string{"--port", "65536"}, "❌ Invalid port: 65536. Port must be between 1 and 65535."},
		{"unknown", []string{"--wat"}, "❌ Unknown option: --wat\nUse --help to see available options"},
		{"positional", []string{"extra"}, "❌ Unexpected argument: extra\nUse --help to see usage information"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, _, err := Parse(tc.args, env(nil))
			if err == nil {
				t.Fatal("Parse() error = nil")
			}
			if err.Error() != tc.want {
				t.Fatalf("error = %q, want %q", err.Error(), tc.want)
			}
		})
	}
}

func TestParseRemovesDuplicatedExecutableArgument(t *testing.T) {
	for _, first := range []string{"gowa-manager", "gowa-manager-go.exe", "/tmp/gowa-manager-linux", `C:\tmp\gowa-manager-windows.exe`} {
		cfg, _, err := Parse([]string{first, "--port", "5050"}, env(nil))
		if err != nil {
			t.Fatalf("Parse(%q) error = %v", first, err)
		}
		if cfg.Port != 5050 {
			t.Fatalf("port = %d", cfg.Port)
		}
	}
}

func TestHelpAndVersionText(t *testing.T) {
	if !strings.Contains(HelpText(), "ADMIN_USERNAME") || !strings.Contains(HelpText(), "--admin-password") {
		t.Fatalf("HelpText() missing legacy options:\n%s", HelpText())
	}
	if !strings.Contains(VersionText(), "Built with Go") {
		t.Fatalf("VersionText() = %q", VersionText())
	}
}

func TestParseResetPassword(t *testing.T) {
	cfg, action, err := Parse([]string{"reset-password", "alice", "--password", "newpassword", "-d", "/x"}, env(nil))
	if err != nil {
		t.Fatalf("Parse() error = %v", err)
	}
	if action != ActionResetPassword || cfg.ResetUsername != "alice" || cfg.ResetPassword != "newpassword" || cfg.DataDir != "/x" {
		t.Fatalf("unexpected result: action=%v cfg=%+v", action, cfg)
	}
	if _, _, err := Parse([]string{"reset-password"}, env(nil)); err == nil {
		t.Fatal("expected error when username is missing")
	}
	if _, _, err := Parse([]string{"--password", "x"}, env(nil)); err == nil {
		t.Fatal("expected --password to be rejected outside reset-password")
	}
}

func TestParseTrustedProxies(t *testing.T) {
	cfg, _, err := Parse(nil, env(map[string]string{"TRUSTED_PROXIES": "127.0.0.1, 10.1.2.3/8,::1"}))
	if err != nil {
		t.Fatalf("Parse() error = %v", err)
	}
	want := []netip.Prefix{netip.MustParsePrefix("127.0.0.1/32"), netip.MustParsePrefix("10.0.0.0/8"), netip.MustParsePrefix("::1/128")}
	if !slices.Equal(cfg.TrustedProxies, want) {
		t.Fatalf("TrustedProxies = %v, want %v", cfg.TrustedProxies, want)
	}
	cfg, _, err = Parse([]string{"--trusted-proxies", "192.0.2.1"}, env(map[string]string{"TRUSTED_PROXIES": "bad"}))
	if err != nil || len(cfg.TrustedProxies) != 1 || cfg.TrustedProxies[0].String() != "192.0.2.1/32" {
		t.Fatalf("flag: TrustedProxies = %v, error = %v", cfg.TrustedProxies, err)
	}
	cfg, _, err = Parse(nil, env(map[string]string{"TRUSTED_PROXIES": "::ffff:10.1.2.3/104,2001:db8::1/32"}))
	want = []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8"), netip.MustParsePrefix("2001:db8::/32")}
	if err != nil || !slices.Equal(cfg.TrustedProxies, want) {
		t.Fatalf("mapped CIDR: TrustedProxies = %v, error = %v", cfg.TrustedProxies, err)
	}
	for _, args := range [][]string{{"--help"}, {"--version"}, {"reset-password", "admin"}} {
		if _, _, err := Parse(args, env(map[string]string{"TRUSTED_PROXIES": "proxy.local"})); err != nil {
			t.Fatalf("%v: error = %v, want the server-only setting ignored", args, err)
		}
	}
	if _, _, err := Parse(nil, env(map[string]string{"TRUSTED_PROXIES": "proxy.local"})); err == nil {
		t.Fatal("invalid proxy: error = nil")
	}
}
