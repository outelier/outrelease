package testgit

import (
	"fmt"
	"os"
	"os/exec"
	"strings"
)

// IsolateRepositoryEnvironment keeps disposable test repositories from using
// the caller's Git directory or temporary commit index.
func IsolateRepositoryEnvironment() error {
	out, err := exec.Command("git", "rev-parse", "--local-env-vars").Output()
	if err != nil {
		return fmt.Errorf("list repository-local Git variables: %w", err)
	}
	for _, name := range strings.Fields(string(out)) {
		_ = os.Unsetenv(name)
	}
	return nil
}
