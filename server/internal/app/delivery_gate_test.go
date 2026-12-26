package app

import (
	"context"
	"testing"
)

func TestCredentialsDoNotEnableDelivery(t *testing.T) {
	t.Setenv("KAIWU_GITHUB_API_TOKEN", "synthetic-api")
	t.Setenv("KAIWU_GITHUB_GIT_TOKEN", "synthetic-git")
	for _, flag := range []string{"", "0", "true", " 1"} {
		t.Setenv("KAIWU_AUTOMATED_DELIVERY", flag)
		if worker, err := buildDelivery(context.Background(), t.TempDir(), nil, nil); worker != nil || err != nil {
			t.Fatalf("switch %q reached automatic worker: %v", flag, err)
		}
	}
}
