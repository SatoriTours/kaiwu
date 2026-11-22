//go:build !linux

package executionenv

import "context"

func HandleLifecycleGate(_ context.Context, args []string) (bool, error) {
	if len(args) != 0 && args[0] == "lifecycle-gate" {
		return true, ErrUnavailable
	}
	return false, nil
}
