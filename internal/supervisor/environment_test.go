package supervisor

import (
	"slices"
	"testing"
)

func TestInheritedEnvironmentDropsManagerCredentials(t *testing.T) {
	t.Setenv("ADMIN_USERNAME", "root")
	t.Setenv("ADMIN_PASSWORD", "hunter2")
	t.Setenv("ADMIN_LINK_SECRET", "link-secret")
	t.Setenv("GOWA_TEST_PASSTHROUGH", "yes")

	env := mergedEnvironment(map[string]string{"INSTANCE_VAR": "1"})
	for _, leaked := range []string{"ADMIN_USERNAME=root", "ADMIN_PASSWORD=hunter2", "ADMIN_LINK_SECRET=link-secret"} {
		if slices.Contains(env, leaked) {
			t.Errorf("child environment contains %q", leaked)
		}
	}
	for _, want := range []string{"GOWA_TEST_PASSTHROUGH=yes", "INSTANCE_VAR=1"} {
		if !slices.Contains(env, want) {
			t.Errorf("child environment misses %q", want)
		}
	}
}
