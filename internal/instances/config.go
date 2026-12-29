package instances

import (
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

type BasicAuthPair struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

type CLIFlags struct {
	// Passed as an environment variable, see ParseEnvironmentVars.
	AccountValidation *bool           `json:"accountValidation,omitempty"`
	BasicAuth         []BasicAuthPair `json:"basicAuth,omitempty"`
	OS                string          `json:"os,omitempty"`
	Webhooks          []string        `json:"webhooks,omitempty"`
	DisabledWebhooks  []string        `json:"disabledWebhooks,omitempty"`
	AutoMarkRead      *bool           `json:"autoMarkRead,omitempty"`
	AutoReply         string          `json:"autoReply,omitempty"`
	BasePath          string          `json:"basePath,omitempty"`
	Debug             *bool           `json:"debug,omitempty"`
	WebhookSecret     string          `json:"webhookSecret,omitempty"`
	WebhookEvents     []string        `json:"webhookEvents,omitempty"`
	WebhookIgnoreJids []string        `json:"webhookIgnoreJids,omitempty"`
	// Only true is passed to GOWA: false is GOWA's default, and leaving the
	// flag out keeps older GOWA versions, which reject unknown flags, starting.
	WebhookIncludeOutgoing *bool `json:"webhookIncludeOutgoing,omitempty"`
	Raw                    map[string]json.RawMessage
}

type InstanceConfig struct {
	Args    any `json:"args,omitempty"`
	Env     any `json:"env,omitempty"`
	EnvVars any `json:"envVars,omitempty"`
	Flags   CLIFlags
	Raw     map[string]json.RawMessage
}

func ParseConfig(configString string) InstanceConfig {
	config, ok := parseConfigObject(configString)
	if !ok {
		return InstanceConfig{Raw: map[string]json.RawMessage{}}
	}
	return config
}

func DefaultConfig() InstanceConfig {
	config := InstanceConfig{
		Args: []string{"rest", "--port=PORT"},
		Flags: CLIFlags{
			OS: "GowaManager",
		},
		Raw: map[string]json.RawMessage{},
	}
	config.Raw["args"] = mustMarshal(config.Args)
	config.Raw["flags"] = flagsToRaw(config.Flags)
	return config
}

func FlagsToArgs(flags CLIFlags) []string {
	args := []string{}
	for _, auth := range flags.BasicAuth {
		args = append(args, "--basic-auth="+auth.Username+":"+auth.Password)
	}
	if flags.OS != "" {
		args = append(args, "--os="+flags.OS)
	}
	if len(flags.Webhooks) > 0 {
		disabled := map[string]bool{}
		for _, webhook := range flags.DisabledWebhooks {
			disabled[webhook] = true
		}
		for _, webhook := range flags.Webhooks {
			if !disabled[webhook] {
				args = append(args, "--webhook="+webhook)
			}
		}
	}
	if flags.AutoMarkRead != nil {
		args = append(args, "--auto-mark-read="+strconv.FormatBool(*flags.AutoMarkRead))
	}
	if flags.AutoReply != "" {
		args = append(args, "--autoreply="+flags.AutoReply)
	}
	if flags.BasePath != "" {
		args = append(args, "--base-path="+flags.BasePath)
	}
	if flags.Debug != nil {
		args = append(args, "--debug="+strconv.FormatBool(*flags.Debug))
	}
	if flags.WebhookSecret != "" {
		args = append(args, "--webhook-secret="+flags.WebhookSecret)
	}
	if len(flags.WebhookEvents) > 0 {
		args = append(args, "--webhook-events="+strings.Join(flags.WebhookEvents, ","))
	}
	if jids := nonEmptyTrimmed(flags.WebhookIgnoreJids); len(jids) > 0 {
		args = append(args, "--webhook-ignore-jids="+strings.Join(jids, ","))
	}
	if flags.WebhookIncludeOutgoing != nil && *flags.WebhookIncludeOutgoing {
		args = append(args, "--webhook-include-outgoing=true")
	}
	return args
}

func nonEmptyTrimmed(values []string) []string {
	result := []string{}
	for _, value := range values {
		if trimmed := strings.TrimSpace(value); trimmed != "" {
			result = append(result, trimmed)
		}
	}
	return result
}

func ProcessArgs(config InstanceConfig, port int) []string {
	return configArgs(config, strconv.Itoa(port))
}

// portPlaceholder stands for the instance's port in the args of a config. It
// must be a word of its own, so SUPPORT and REPORT are left alone.
var portPlaceholder = regexp.MustCompile(`\bPORT\b`)

// configArgs is the GOWA command line of a config, with portText in place of
// the PORT placeholder. Flags have no placeholder: their values, such as
// passwords and webhook URLs, are passed on as they are.
func configArgs(config InstanceConfig, portText string) []string {
	args := []string{}
	switch value := config.Args.(type) {
	case []string:
		args = append(args, value...)
	case string:
		if strings.TrimSpace(value) != "" {
			args = append(args, strings.Fields(value)...)
		}
	case []any:
		for _, item := range value {
			if text, ok := item.(string); ok {
				args = append(args, text)
			}
		}
	}
	for i, arg := range args {
		args[i] = portPlaceholder.ReplaceAllLiteralString(arg, portText)
	}
	return append(args, FlagsToArgs(config.Flags)...)
}

func ParseEnvironmentVars(config InstanceConfig, port int, base map[string]string) map[string]string {
	env := map[string]string{}
	for key, value := range base {
		env[key] = value
	}
	env["PORT"] = strconv.Itoa(port)

	if config.Env != nil {
		mergeEnvValue(env, config.Env)
	} else if config.EnvVars != nil {
		mergeEnvValue(env, config.EnvVars)
	}
	// GOWA v10.6.0 removed --account-validation and does not start with an
	// unknown flag. Older versions also read this variable; newer ones ignore it.
	if config.Flags.AccountValidation != nil {
		env["WHATSAPP_ACCOUNT_VALIDATION"] = strconv.FormatBool(*config.Flags.AccountValidation)
	}
	return env
}

// ValidateConfig reports the first field of a submitted config that could not
// be used, wrapped in ErrInvalidConfig. Reading a stored config skips such
// fields, so without this check they would be lost without a word. Unknown
// fields are fine. Values are not part of the error: they may be secrets.
func ValidateConfig(configString string) error {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal([]byte(configString), &raw); err != nil || raw == nil {
		return fmt.Errorf("%w: it must be a JSON object", ErrInvalidConfig)
	}
	if !decodesTo[string](raw["args"]) && !isStringList(raw["args"]) {
		return fmt.Errorf("%w: args must be a string or a list of strings", ErrInvalidConfig)
	}
	for _, name := range []string{"env", "envVars"} {
		if !decodesTo[string](raw[name]) && !isStringMap(raw[name]) {
			return fmt.Errorf("%w: %s must be an object with string values", ErrInvalidConfig, name)
		}
	}
	if !decodesTo[map[string]json.RawMessage](raw["flags"]) {
		return fmt.Errorf("%w: flags must be an object", ErrInvalidConfig)
	}
	var flags map[string]json.RawMessage
	_ = json.Unmarshal(raw["flags"], &flags)
	for _, group := range []struct {
		names []string
		valid func(json.RawMessage) bool
		want  string
	}{
		{[]string{"accountValidation", "autoMarkRead", "debug", "webhookIncludeOutgoing"}, decodesTo[bool], "true or false"},
		{[]string{"os", "autoReply", "basePath", "webhookSecret"}, decodesTo[string], "a string"},
		{[]string{"webhooks", "disabledWebhooks", "webhookEvents", "webhookIgnoreJids"}, isStringList, "a list of strings"},
		{[]string{"basicAuth"}, isBasicAuthList, "a list of objects with a username and a password"},
	} {
		for _, name := range group.names {
			if !group.valid(flags[name]) {
				return fmt.Errorf("%w: flags.%s must be %s", ErrInvalidConfig, name, group.want)
			}
		}
	}
	return nil
}

// decodesTo reports whether a config field is absent, null, or a T.
func decodesTo[T any](value json.RawMessage) bool {
	var dest T
	return value == nil || json.Unmarshal(value, &dest) == nil
}

// The checks below decode into pointers, because decoding null into a plain
// string succeeds and would hide a missing value.

func isStringList(value json.RawMessage) bool {
	var items []*string
	return value == nil || json.Unmarshal(value, &items) == nil && !slices.Contains(items, nil)
}

func isStringMap(value json.RawMessage) bool {
	var items map[string]*string
	if value == nil {
		return true
	}
	if json.Unmarshal(value, &items) != nil {
		return false
	}
	for _, item := range items {
		if item == nil {
			return false
		}
	}
	return true
}

func isBasicAuthList(value json.RawMessage) bool {
	var pairs []struct{ Username, Password *string }
	if value == nil {
		return true
	}
	if json.Unmarshal(value, &pairs) != nil {
		return false
	}
	for _, pair := range pairs {
		if pair.Username == nil || pair.Password == nil {
			return false
		}
	}
	return true
}

func NormalizeUpdateConfig(existingConfig string, nextConfig *string, instanceKey string) string {
	source := existingConfig
	if nextConfig != nil {
		source = *nextConfig
	}
	config, ok := parseConfigObject(source)
	if !ok && nextConfig != nil {
		config, ok = parseConfigObject(existingConfig)
	}
	if !ok {
		config = InstanceConfig{Raw: map[string]json.RawMessage{}}
	}
	config.Flags.BasePath = "/app/" + instanceKey
	return configToJSON(config)
}

func BuildCreateConfig(userConfig *string, instanceKey string) string {
	config := DefaultConfig()
	if userConfig != nil {
		if parsed, ok := parseConfigObject(*userConfig); ok {
			config = mergeCreateConfig(config, parsed)
		}
	}
	config.Flags.BasePath = "/app/" + instanceKey
	return configToJSON(config)
}

func parseConfigObject(configString string) (InstanceConfig, bool) {
	if strings.TrimSpace(configString) == "" {
		return InstanceConfig{Raw: map[string]json.RawMessage{}}, true
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal([]byte(configString), &raw); err != nil || raw == nil {
		return InstanceConfig{}, false
	}
	return configFromRaw(raw), true
}

func configFromRaw(raw map[string]json.RawMessage) InstanceConfig {
	config := InstanceConfig{Raw: cloneRaw(raw)}
	if value, ok := raw["args"]; ok {
		_ = json.Unmarshal(value, &config.Args)
	}
	if value, ok := raw["env"]; ok {
		_ = json.Unmarshal(value, &config.Env)
	}
	if value, ok := raw["envVars"]; ok {
		_ = json.Unmarshal(value, &config.EnvVars)
	}
	if value, ok := raw["flags"]; ok {
		var flagsRaw map[string]json.RawMessage
		if err := json.Unmarshal(value, &flagsRaw); err == nil && flagsRaw != nil {
			config.Flags = flagsFromRaw(flagsRaw)
		}
	}
	return config
}

func flagsFromRaw(raw map[string]json.RawMessage) CLIFlags {
	flags := CLIFlags{Raw: cloneRaw(raw)}
	_ = json.Unmarshal(raw["accountValidation"], &flags.AccountValidation)
	_ = json.Unmarshal(raw["basicAuth"], &flags.BasicAuth)
	_ = json.Unmarshal(raw["os"], &flags.OS)
	_ = json.Unmarshal(raw["webhooks"], &flags.Webhooks)
	_ = json.Unmarshal(raw["disabledWebhooks"], &flags.DisabledWebhooks)
	_ = json.Unmarshal(raw["autoMarkRead"], &flags.AutoMarkRead)
	_ = json.Unmarshal(raw["autoReply"], &flags.AutoReply)
	_ = json.Unmarshal(raw["basePath"], &flags.BasePath)
	_ = json.Unmarshal(raw["debug"], &flags.Debug)
	_ = json.Unmarshal(raw["webhookSecret"], &flags.WebhookSecret)
	_ = json.Unmarshal(raw["webhookEvents"], &flags.WebhookEvents)
	_ = json.Unmarshal(raw["webhookIgnoreJids"], &flags.WebhookIgnoreJids)
	_ = json.Unmarshal(raw["webhookIncludeOutgoing"], &flags.WebhookIncludeOutgoing)
	return flags
}

func mergeEnvValue(env map[string]string, value any) {
	switch typed := value.(type) {
	case map[string]string:
		for key, value := range typed {
			env[key] = value
		}
	case map[string]any:
		for key, value := range typed {
			if text, ok := value.(string); ok {
				env[key] = text
			}
		}
	case string:
		for _, pair := range strings.Fields(typed) {
			key, value, ok := strings.Cut(pair, "=")
			if ok && key != "" {
				env[key] = value
			}
		}
	}
}

func mergeCreateConfig(base InstanceConfig, user InstanceConfig) InstanceConfig {
	merged := InstanceConfig{Raw: cloneRaw(base.Raw), Args: base.Args, Flags: base.Flags}
	for key, value := range user.Raw {
		merged.Raw[key] = value
	}
	if user.Args != nil {
		merged.Args = user.Args
	}
	if user.Env != nil {
		merged.Env = user.Env
	}
	if user.EnvVars != nil {
		merged.EnvVars = user.EnvVars
	}
	merged.Flags = mergeFlags(base.Flags, user.Flags)
	return merged
}

func mergeFlags(base CLIFlags, user CLIFlags) CLIFlags {
	merged := base
	merged.Raw = cloneRaw(base.Raw)
	for key, value := range user.Raw {
		merged.Raw[key] = append(json.RawMessage(nil), value...)
	}
	if user.AccountValidation != nil {
		merged.AccountValidation = user.AccountValidation
	}
	if user.BasicAuth != nil {
		merged.BasicAuth = user.BasicAuth
	}
	if user.OS != "" {
		merged.OS = user.OS
	}
	if user.Webhooks != nil {
		merged.Webhooks = user.Webhooks
	}
	if user.DisabledWebhooks != nil {
		merged.DisabledWebhooks = user.DisabledWebhooks
	}
	if user.AutoMarkRead != nil {
		merged.AutoMarkRead = user.AutoMarkRead
	}
	if user.AutoReply != "" {
		merged.AutoReply = user.AutoReply
	}
	if user.BasePath != "" {
		merged.BasePath = user.BasePath
	}
	if user.Debug != nil {
		merged.Debug = user.Debug
	}
	if user.WebhookSecret != "" {
		merged.WebhookSecret = user.WebhookSecret
	}
	if user.WebhookEvents != nil {
		merged.WebhookEvents = user.WebhookEvents
	}
	if user.WebhookIgnoreJids != nil {
		merged.WebhookIgnoreJids = user.WebhookIgnoreJids
	}
	if user.WebhookIncludeOutgoing != nil {
		merged.WebhookIncludeOutgoing = user.WebhookIncludeOutgoing
	}
	return merged
}

func configToJSON(config InstanceConfig) string {
	raw := cloneRaw(config.Raw)
	if config.Args != nil {
		raw["args"] = mustMarshal(config.Args)
	}
	if config.Env != nil {
		raw["env"] = mustMarshal(config.Env)
	}
	if config.EnvVars != nil {
		raw["envVars"] = mustMarshal(config.EnvVars)
	}
	raw["flags"] = flagsToRaw(config.Flags)
	encoded, _ := json.Marshal(raw)
	return string(encoded)
}

func flagsToRaw(flags CLIFlags) json.RawMessage {
	raw := cloneRaw(flags.Raw)
	if flags.AccountValidation != nil {
		raw["accountValidation"] = mustMarshal(flags.AccountValidation)
	}
	if flags.BasicAuth != nil {
		raw["basicAuth"] = mustMarshal(flags.BasicAuth)
	}
	if flags.OS != "" {
		raw["os"] = mustMarshal(flags.OS)
	}
	if flags.Webhooks != nil {
		raw["webhooks"] = mustMarshal(flags.Webhooks)
	}
	if flags.DisabledWebhooks != nil {
		raw["disabledWebhooks"] = mustMarshal(flags.DisabledWebhooks)
	}
	if flags.AutoMarkRead != nil {
		raw["autoMarkRead"] = mustMarshal(flags.AutoMarkRead)
	}
	if flags.AutoReply != "" {
		raw["autoReply"] = mustMarshal(flags.AutoReply)
	}
	if flags.BasePath != "" {
		raw["basePath"] = mustMarshal(flags.BasePath)
	}
	if flags.Debug != nil {
		raw["debug"] = mustMarshal(flags.Debug)
	}
	if flags.WebhookSecret != "" {
		raw["webhookSecret"] = mustMarshal(flags.WebhookSecret)
	}
	if flags.WebhookEvents != nil {
		raw["webhookEvents"] = mustMarshal(flags.WebhookEvents)
	}
	if flags.WebhookIgnoreJids != nil {
		raw["webhookIgnoreJids"] = mustMarshal(flags.WebhookIgnoreJids)
	}
	if flags.WebhookIncludeOutgoing != nil {
		raw["webhookIncludeOutgoing"] = mustMarshal(flags.WebhookIncludeOutgoing)
	}
	return mustMarshal(raw)
}

func cloneRaw(raw map[string]json.RawMessage) map[string]json.RawMessage {
	cloned := map[string]json.RawMessage{}
	for key, value := range raw {
		cloned[key] = append(json.RawMessage(nil), value...)
	}
	return cloned
}

func mustMarshal(value any) json.RawMessage {
	encoded, _ := json.Marshal(value)
	return encoded
}
