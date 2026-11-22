//go:build !linux

package agent

import (
	"context"
	"github.com/SatoriTours/kaiwu/server/internal/executionenv"
	"github.com/SatoriTours/kaiwu/server/internal/pirpc"
	"github.com/SatoriTours/kaiwu/server/internal/workbench"
)

type lifecycleRuntime struct{}

func (m *Manager) newLifecycleLaunch(_ context.Context, _ workbench.Conversation, _ *instance, spec pirpc.LaunchSpec) (*lifecycleRuntime, pirpc.LaunchSpec, error) {
	if m.cfg.LifecycleHelper != "" {
		return nil, spec, executionenv.ErrUnavailable
	}
	return nil, spec, nil
}
func (*lifecycleRuntime) connect(context.Context, *Manager, *instance, pirpc.LaunchSpec) error {
	return executionenv.ErrUnavailable
}
func (*lifecycleRuntime) closeWitness() {}
func (*Manager) finishLifecycleProcess(context.Context, string, *instance, *pirpc.Client, string) error {
	return executionenv.ErrUnavailable
}
func (*Manager) cleanupLifecycleForFailure(string, *instance, *pirpc.Client, string) {}
func (*Manager) lifecycleAvailable() bool                                            { return false }
func (*Manager) lifecycleCapable(*instance) bool                                     { return false }

func (*Manager) RecoverLifecycleForIntent(workbench.Command) error { return nil }

func (*Manager) monitorLifecycle(string, *instance, *pirpc.Client) {}
