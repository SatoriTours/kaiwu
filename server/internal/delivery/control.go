package delivery

import (
	"context"

	"github.com/SatoriTours/kaiwu/server/internal/workbench"
)

// Accept records the explicit, token-bound acceptance of one completed
// delivery cycle. The store owns the contract; the manager exposes it so
// callers never touch store internals directly.
func (m *Manager) Accept(ctx context.Context, operationID, deliveryID, token string, expectedVersion uint64) (workbench.Receipt, error) {
	d, err := m.store.Delivery(deliveryID)
	if err != nil {
		return workbench.Receipt{}, err
	}
	// Stale versions cannot mutate the store, but may replay a receipt.
	if expectedVersion > d.Version {
		return workbench.Receipt{}, workbench.Conflict("交付阶段已变化")
	}
	if d.Version == expectedVersion {
		if d.Phase != "awaiting_acceptance" || token == "" || d.AcceptanceToken != token {
			return workbench.Receipt{}, workbench.Conflict("验收令牌无效，请使用最新周期的令牌")
		}
		lease, err := m.cfg.Agent.AcquireDeliveryLease(ctx, d.ID, "project_task")
		if err != nil {
			return workbench.Receipt{}, err
		}
		defer lease.Release(true)
		if code, reason := m.verifyIntegration(ctx, d); code != "" {
			m.block(d, code, reason)
			return workbench.Receipt{}, workbench.Conflict(reason)
		}
	}
	return m.store.AcceptDelivery(operationID, deliveryID, token, expectedVersion)
}

// Control applies pause/resume/cancel/extend_budget to one delivery cycle.
// Cancel verifies the writer first: while any writer occupies the task (or
// the owner lock refuses the check), the cycle must not terminate.
func (m *Manager) Control(ctx context.Context, operationID, deliveryID, action string, expectedVersion uint64) (workbench.Receipt, error) {
	if action == "cancel" {
		lease, err := m.cfg.Agent.AcquireDeliveryLease(ctx, deliveryID, "task")
		if err != nil {
			return workbench.Receipt{}, workbench.Conflict("写入者核查未通过，不能终止交付")
		}
		_ = lease.Release(true)
	}
	r, err := m.store.ControlDelivery(operationID, deliveryID, action, "", expectedVersion)
	if err != nil {
		return r, err
	}
	if action == "pause" || action == "cancel" {
		m.dropLease(deliveryID, false)
	}
	return r, nil
}
