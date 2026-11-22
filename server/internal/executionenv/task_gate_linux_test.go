package executionenv

import (
	"strings"
	"testing"
)

func TestLifecycleGateAuthorizesOnceAndBindsCompleteRequest(t *testing.T) {
	expect := GateIdentity{Identity: inspectIdentity(), RoundID: "round-123"}
	expect.PID = 123
	expect.Challenge = strings.Repeat("e", 64)
	spec := GateSpec{Program: "/bin/true", Dir: "/tmp", Args: []string{"original"}, Env: []string{"PATH=/usr/bin:/bin"}}
	grant, err := NewGateGrant(expect, spec)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"round", "invocation", "bind", "spec", "revoked", "correct"} {
		t.Run(name, func(t *testing.T) {
			gate := gateAuthorization{expect: expect}
			req := grant
			switch name {
			case "round":
				req.Identity.RoundID = "some-other-round"
			case "invocation":
				req.Identity.Identity.InvocationID = strings.Repeat("f", 32)
			case "bind":
				req.Identity.Challenge = strings.Repeat("f", 64)
			case "spec":
				req.Spec.Args = []string{"substituted"}
			case "revoked":
				gate.closed = true
			}
			err := gate.accept(req)
			if (err == nil) != (name == "correct") {
				t.Fatalf("accept=%v for %s", err, name)
			}
			if err := gate.accept(grant); err == nil {
				t.Fatal("late or replayed authorization admitted a second launch")
			}
		})
	}
}
