package agent

import (
	"strconv"
	"testing"
)

func TestDeliveryCapacityReservation(t *testing.T) {
	m := &Manager{instances: map[string]*instance{}}
	for i := 0; i < 7; i++ {
		m.instances[strconv.Itoa(i)] = &instance{}
	}
	release, ok := m.ReserveDeliverySession("original")
	if !ok {
		t.Fatal("free slot was not reserved")
	}
	if m.sessionAvailable("other") || !m.sessionAvailable("original") || !m.sessionAvailable("1") {
		t.Fatal("reservation was not exclusive")
	}
	if _, ok := m.ReserveDeliverySession("other"); ok {
		t.Fatal("ninth slot granted")
	}
	release()
	if !m.sessionAvailable("other") {
		t.Fatal("slot not returned")
	}
}
