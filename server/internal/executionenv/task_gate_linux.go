package executionenv

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"io"
	"net"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

const gateLimit = 1 << 20
const gateBudget = 12 * time.Second
const GateCommand = "lifecycle-gate"
const GatePiExited = "pi-exited"

type GateSpec struct {
	Program, Dir string
	Args, Env    []string
}
type GateIdentity struct {
	Identity           Identity
	RoundID, Challenge string
	PID                int
}
type GateGrant struct {
	Identity GateIdentity
	Spec     GateSpec
	Digest   string
}

func (i GateIdentity) valid() bool {
	return i.Identity.Validate(true) == nil && i.RoundID != "" && len(i.RoundID) <= 128 && i.PID > 0 && specHashPattern.MatchString(i.Challenge)
}
func NewGateGrant(i GateIdentity, s GateSpec) (GateGrant, error) {
	if !i.valid() || !absolutePath(s.Program) || !absolutePath(s.Dir) || s.Env == nil {
		return GateGrant{}, ErrInvalid
	}
	for _, a := range s.Args {
		if strings.ContainsRune(a, 0) {
			return GateGrant{}, ErrInvalid
		}
	}
	for _, e := range s.Env {
		k, _, ok := strings.Cut(e, "=")
		if !ok || k == "" || strings.ContainsRune(e, 0) {
			return GateGrant{}, ErrInvalid
		}
	}
	body, err := json.Marshal(s)
	if err != nil || len(body) > gateLimit-4096 {
		return GateGrant{}, ErrInvalid
	}
	// The challenge is never persisted, so the journal digest isn't a
	// guessable hash of credential values.
	mac := hmac.New(sha256.New, []byte(i.Challenge))
	_, _ = mac.Write(body)
	return GateGrant{Identity: i, Spec: s, Digest: hex.EncodeToString(mac.Sum(nil))}, nil
}

type gateAuthorization struct {
	expect GateIdentity
	closed bool
}

func (a *gateAuthorization) accept(g GateGrant) error {
	if a.closed {
		return ErrConflict
	}
	a.closed = true
	if a.expect != g.Identity {
		return ErrConflict
	}
	verified, err := NewGateGrant(a.expect, g.Spec)
	if err != nil || !hmac.Equal([]byte(verified.Digest), []byte(g.Digest)) {
		return ErrConflict
	}
	return nil
}

type GatePeer struct {
	PID int
	fd  int
}

func (p GatePeer) Close() { _ = unix.Close(p.fd) }
func (p GatePeer) Live() bool {
	if p.fd < 0 {
		return false
	}
	n, err := unix.Poll([]unix.PollFd{{Fd: int32(p.fd), Events: unix.POLLIN}}, 0)
	return err == nil && n == 0 && unix.PidfdSendSignal(p.fd, 0, nil, 0) == nil
}

// PinGatePeer binds the actual Unix connection, not a PID supplied by JSON.
func PinGatePeer(c *net.UnixConn) (GatePeer, error) {
	p := GatePeer{fd: -1}
	raw, err := c.SyscallConn()
	if err != nil {
		return p, ErrUnavailable
	}
	ok := false
	err = raw.Control(func(s uintptr) {
		u, e := unix.GetsockoptUcred(int(s), unix.SOL_SOCKET, unix.SO_PEERCRED)
		if e != nil || u.Pid <= 0 || u.Uid != uint32(os.Geteuid()) {
			return
		}
		p.PID = int(u.Pid)
		p.fd, e = unix.GetsockoptInt(int(s), unix.SOL_SOCKET, unix.SO_PEERPIDFD)
		if e != nil || p.fd < 0 {
			return
		}
		v, e := unix.FcntlInt(uintptr(p.fd), unix.F_GETFD, 0)
		ok = e == nil && v&unix.FD_CLOEXEC != 0 && p.Live()
	})
	if err != nil || !ok {
		if p.fd >= 0 {
			p.Close()
		}
		return GatePeer{fd: -1}, ErrUnavailable
	}
	return p, nil
}

func GateStartTicks(pid int) (string, error) {
	b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return "", ErrUnavailable
	}
	i := strings.LastIndex(string(b), ") ")
	if i < 0 {
		return "", ErrUnavailable
	}
	f := strings.Fields(string(b[i+2:]))
	if len(f) < 20 {
		return "", ErrUnavailable
	}
	if v, err := strconv.ParseUint(f[19], 10, 64); err != nil || v == 0 {
		return "", ErrUnavailable
	}
	return f[19], nil
}

func WriteGateMessage(c *net.UnixConn, v any) error {
	b, err := json.Marshal(v)
	if err != nil || len(b) > gateLimit {
		return ErrInvalid
	}
	raw := binary.BigEndian.AppendUint32(make([]byte, 0, len(b)+4), uint32(len(b)))
	raw = append(raw, b...)
	if n, e := c.Write(raw); e != nil || n != len(raw) {
		return ErrUnavailable
	}
	return nil
}

func ReadGateMessage(c *net.UnixConn, v any) error {
	var head [4]byte
	if _, err := io.ReadFull(c, head[:]); err != nil {
		return ErrUnavailable
	}
	n := binary.BigEndian.Uint32(head[:])
	if n == 0 || n > gateLimit {
		return ErrInvalid
	}
	b := make([]byte, n)
	if _, err := io.ReadFull(c, b); err != nil {
		return ErrUnavailable
	}
	if err := json.Unmarshal(b, v); err != nil {
		return ErrInvalid
	}
	return nil
}

func gateRuntimeIdentity(run, boot string) (Identity, error) {
	i := Identity{RunID: run, BootID: boot, Unit: "kaiwu-exec-" + run + ".service", InvocationID: os.Getenv("INVOCATION_ID")}
	b, err := os.ReadFile("/proc/sys/kernel/random/boot_id")
	if err != nil || strings.TrimSpace(string(b)) != boot {
		return Identity{}, ErrUnavailable
	}
	b, err = os.ReadFile("/proc/self/cgroup")
	if err != nil || !strings.HasPrefix(string(b), "0::/") || strings.Count(string(b), "\n") != 1 {
		return Identity{}, ErrUnavailable
	}
	i.ControlGroup = strings.TrimSuffix(strings.TrimPrefix(string(b), "0::"), "\n")
	if i.Validate(true) != nil {
		return Identity{}, ErrUnavailable
	}
	return i, nil
}

// HandleLifecycleGate runs in the new unit, never in the server host. The
// original authenticated endpoint may deliver exactly one launch grant.
func HandleLifecycleGate(ctx context.Context, args []string) (bool, error) {
	if len(args) == 0 || args[0] != GateCommand {
		return false, nil
	}
	if len(args) != 7 {
		return true, ErrInvalid
	}
	return true, runLifecycleGate(ctx, args[1:])
}
func runLifecycleGate(ctx context.Context, args []string) error {
	host, err := strconv.Atoi(args[4])
	if err != nil || host < 1 {
		return ErrInvalid
	}
	if !absolutePath(args[0]) {
		return ErrInvalid
	}
	i, err := gateRuntimeIdentity(args[1], args[2])
	if err != nil {
		return err
	}
	wait, cancel := context.WithTimeout(ctx, gateBudget)
	defer cancel()
	conn, err := (&net.Dialer{}).DialContext(wait, "unix", args[0])
	if err != nil {
		return ErrUnavailable
	}
	c := conn.(*net.UnixConn)
	defer c.Close()
	d, _ := wait.Deadline()
	_ = c.SetDeadline(d)
	p, err := PinGatePeer(c)
	if err != nil {
		return err
	}
	defer p.Close()
	start, err := GateStartTicks(p.PID)
	if err != nil || p.PID != host || start != args[5] || !p.Live() {
		return ErrUnavailable
	}
	challenge := make([]byte, 32)
	if _, err := rand.Read(challenge); err != nil {
		return ErrUnavailable
	}
	hello := GateIdentity{Identity: i, RoundID: args[3], Challenge: hex.EncodeToString(challenge), PID: os.Getpid()}
	if err := WriteGateMessage(c, hello); err != nil {
		return err
	}
	var g GateGrant
	if err := ReadGateMessage(c, &g); err != nil {
		return err
	}
	auth := gateAuthorization{expect: hello}
	if err := auth.accept(g); err != nil || !p.Live() || wait.Err() != nil {
		return ErrUnavailable
	}
	cmd := exec.Command(g.Spec.Program, g.Spec.Args...)
	cmd.Dir, cmd.Env = g.Spec.Dir, g.Spec.Env
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	if err := cmd.Start(); err != nil {
		return ErrUnavailable
	}
	// No RPC or control descriptor copies are retained by the anchor.
	_ = os.Stdin.Close()
	_ = os.Stdout.Close()
	_ = os.Stderr.Close()
	_ = WriteGateMessage(c, true) // if this is lost, never grant again
	_ = c.SetDeadline(time.Time{})
	done := make(chan struct{})
	go func() { _ = cmd.Wait(); close(done) }()
	select {
	case <-ctx.Done():
		return nil
	case <-done:
	}
	_ = c.SetWriteDeadline(time.Now().Add(time.Second))
	_ = WriteGateMessage(c, GatePiExited)
	// Give the still-running host a bounded opportunity to close the unit
	// after direct pi exit. This wait does not assert group emptiness.
	anchor := time.NewTimer(12 * time.Second)
	defer anchor.Stop()
	select {
	case <-ctx.Done():
	case <-anchor.C:
	}
	return nil
}
