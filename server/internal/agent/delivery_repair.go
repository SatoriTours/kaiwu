package agent

import (
	"context"

	"github.com/SatoriTours/kaiwu/server/internal/workbench"
)

// Count a reserved slot only while the original conversation has no
// instance. Other conversations cannot consume it between claim and Send.
func (m *Manager) sessionAvailable(id string) bool {
	if m.instances[id] != nil || m.deliverySlots[id] {
		return true
	}
	used := len(m.instances)
	for key := range m.deliverySlots {
		if m.instances[key] == nil {
			used++
		}
	}
	return used < 8
}

func (m *Manager) ReserveDeliverySession(id string) (func(), bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed || m.deliverySlots[id] || !m.sessionAvailable(id) {
		return nil, false
	}
	if m.deliverySlots == nil {
		m.deliverySlots = map[string]bool{}
	}
	m.deliverySlots[id] = true
	return func() { m.mu.Lock(); defer m.mu.Unlock(); delete(m.deliverySlots, id) }, true
}

// DispatchRepair claims one bounded repair job and sends its system prompt to
// the delivery's original conversation. Claim is the idempotent admission; a
// repeated dispatch of the same job never re-charges the budget and never
// sends a second request. Send failure leaves the job dispatching so the
// repair loop (delivery manager) can analyze or re-drive it later; no blind
// resend happens here.
func (m *Manager) DispatchRepair(ctx context.Context, deliveryID, jobID string) error {
	repair, ok, err := m.store.ClaimDeliveryRepair(jobID)
	if err != nil {
		return err
	}
	if !ok {
		return nil
	}
	if err = m.store.MarkRepairDispatching(jobID); err != nil {
		return err
	}
	d, err := m.store.Delivery(deliveryID)
	if err != nil {
		return err
	}
	t, ok := m.store.Snapshot().Tasks[d.TaskID]
	if !ok || t.ConversationID == "" {
		return workbench.Missing()
	}
	return m.Send(t.ConversationID, repair.MessageID)
}
