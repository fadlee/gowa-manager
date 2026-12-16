package instances

import (
	"strconv"
	"strings"
)

// CommandPreviewLine is one argument GOWA starts with. Change is "added" or
// "removed" for an argument a draft config adds to or drops from the saved
// one, and empty when both have it.
type CommandPreviewLine struct {
	Arg    string `json:"arg"`
	Change string `json:"change,omitempty"`
}

const maskedValue = "••••••"

// CommandPreview lists the arguments GOWA starts with for an instance. The
// saved side is built as Start builds it; the draft side, when given, as
// Update would store it. Passwords and secrets are masked after comparing,
// so a changed secret still shows as removed and added.
func CommandPreview(instance Instance, draftConfig *string) []CommandPreviewLine {
	portText := "PORT"
	if instance.Port != nil {
		portText = strconv.Itoa(*instance.Port)
	}
	saved := replacePort(configArgs(ParseConfig(instance.Config)), portText)
	draft := saved
	if draftConfig != nil {
		next := NormalizeUpdateConfig(instance.Config, draftConfig, instance.Key)
		draft = replacePort(configArgs(ParseConfig(next)), portText)
	}

	unmatched := map[string]int{}
	for _, arg := range saved {
		unmatched[arg]++
	}
	lines := make([]CommandPreviewLine, 0, len(draft))
	for _, arg := range draft {
		change := "added"
		if unmatched[arg] > 0 {
			unmatched[arg]--
			change = ""
		}
		lines = append(lines, CommandPreviewLine{Arg: maskSecretArg(arg), Change: change})
	}
	for _, arg := range saved {
		if unmatched[arg] > 0 {
			unmatched[arg]--
			lines = append(lines, CommandPreviewLine{Arg: maskSecretArg(arg), Change: "removed"})
		}
	}
	return lines
}

func maskSecretArg(arg string) string {
	if value, ok := strings.CutPrefix(arg, "--basic-auth="); ok {
		if user, _, found := strings.Cut(value, ":"); found {
			return "--basic-auth=" + user + ":" + maskedValue
		}
		return "--basic-auth=" + maskedValue
	}
	if _, ok := strings.CutPrefix(arg, "--webhook-secret="); ok {
		return "--webhook-secret=" + maskedValue
	}
	return arg
}
