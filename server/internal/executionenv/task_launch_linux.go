package executionenv

import (
	"context"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

type TaskLaunch struct {
	Identity Identity
	RoundID  string
	Args     []string
	Watch    *CgroupExitWatch
	Binding  CgroupBinding
	listener *net.UnixListener
	control  *net.UnixConn
	PiExit   <-chan string
	dir      string
}

func PrepareTaskLaunch(identity Identity, round, helper string, maximum time.Duration) (*TaskLaunch, error) {
	if identity.Validate(false) != nil || identity.InvocationID != "" || round == "" || !absolutePath(helper) {
		return nil, ErrInvalid
	}
	if maximum < 0 || maximum > 90*time.Second {
		return nil, ErrInvalid
	}
	if !TaskUnitSupported() {
		return nil, ErrUnavailable
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	var out inspectionOutput
	cmd := exec.CommandContext(ctx, "/usr/bin/systemctl", "--user", "--no-pager", "show", "--property=Id,LoadState", "--", identity.Unit)
	cmd.Stdout = &out
	if err := cmd.Run(); err != nil || out.overflow || out.buffer.String() != "Id="+identity.Unit+"\nLoadState=not-found\n" {
		return nil, ErrUnavailable
	}
	home, err := GateStartTicks(os.Getpid())
	if err != nil {
		return nil, err
	}
	dir, err := os.MkdirTemp("/tmp", "kaiwu-gate-")
	if err != nil {
		return nil, ErrUnavailable
	}
	sock := filepath.Join(dir, "control.sock")
	l, err := net.ListenUnix("unix", &net.UnixAddr{Name: sock, Net: "unix"})
	if err != nil {
		os.Remove(dir)
		return nil, ErrUnavailable
	}
	if err := os.Chmod(sock, 0600); err != nil {
		l.Close()
		os.Remove(dir)
		return nil, ErrUnavailable
	}
	uid := strconv.Itoa(os.Geteuid())
	args := []string{"--user", "--quiet", "--pipe", "--wait", "--service-type=exec", "--expand-environment=no", "--unit=" + identity.Unit,
		"--property=Restart=no", "--property=ExitType=cgroup", "--property=KillMode=control-group", "--property=TimeoutStopSec=3s",
		"--property=NoNewPrivileges=yes", "--property=ProtectControlGroups=yes",
		"--property=CPUQuota=100%", "--property=MemoryMax=512M", "--property=TasksMax=128",
		"--property=InaccessiblePaths=-/run/user/" + uid + "/bus -/run/user/" + uid + "/systemd/private"}
	if maximum > 0 {
		args = append(args, "--property=RuntimeMaxSec="+maximum.String())
	}
	args = append(args, "--", helper, GateCommand, sock, identity.RunID, identity.BootID, round, strconv.Itoa(os.Getpid()), home)
	return &TaskLaunch{Identity: identity, RoundID: round, Args: args, listener: l, dir: dir}, nil
}

func (t *TaskLaunch) CloseListener() {
	if t.listener != nil {
		_ = t.listener.Close()
		t.listener = nil
	}
	if t.dir != "" {
		_ = os.Remove(t.dir)
		t.dir = ""
	}
}

func (t *TaskLaunch) Connect(ctx context.Context, spec GateSpec, bind func(CgroupBinding) error, grant func(digest string, send func() error) error) error {
	if bind == nil || grant == nil || t.listener == nil {
		return ErrUnavailable
	}
	ctx, cancel := context.WithTimeout(ctx, 9*time.Second)
	defer cancel()
	deadline, _ := ctx.Deadline()
	if err := t.listener.SetDeadline(deadline); err != nil {
		return ErrUnavailable
	}
	for {
		// Loop only on our deadline: cancellation before any connection can be
		// noticed in a bounded period, without a detached accept goroutine.
		if err := ctx.Err(); err != nil {
			return err
		}
		_ = t.listener.SetDeadline(time.Now().Add(200 * time.Millisecond))
		c, err := t.listener.AcceptUnix()
		if e, ok := err.(net.Error); ok && e.Timeout() {
			continue
		}
		if err != nil {
			return ErrUnavailable
		}
		transfer := false
		defer func() {
			if !transfer {
				c.Close()
			}
		}()
		_ = c.SetDeadline(deadline)
		peer, err := PinGatePeer(c)
		if err != nil {
			return err
		}
		defer peer.Close()
		var hello GateIdentity
		if err = ReadGateMessage(c, &hello); err != nil {
			return err
		}
		if hello.PID != peer.PID || hello.RoundID != t.RoundID || hello.Identity.RunID != t.Identity.RunID || hello.Identity.BootID != t.Identity.BootID {
			return ErrConflict
		}
		unit, err := InspectTaskUnit(ctx, t.Identity)
		if err != nil || unit.Identity != hello.Identity || unit.MainPID != peer.PID {
			return ErrConflict
		}
		cg, err := os.ReadFile(fmt.Sprintf("/proc/%d/cgroup", peer.PID))
		if err != nil || strings.TrimSpace(string(cg)) != "0::"+unit.Identity.ControlGroup || !peer.Live() {
			return ErrConflict
		}
		b, err := BindCgroup(ctx, unit.Identity)
		if err != nil {
			return err
		}
		after, err := InspectTaskUnit(ctx, unit.Identity)
		if err != nil || after != unit || !peer.Live() {
			return ErrConflict
		}
		w, err := ArmCgroupExit(ctx, b)
		if err != nil {
			return err
		}
		t.Binding, t.Watch = b, w
		if err := bind(b); err != nil {
			return err
		}
		g, err := NewGateGrant(hello, spec)
		if err != nil {
			return err
		}
		if err := grant(g.Digest, func() error {
			if ctx.Err() != nil || !peer.Live() {
				return ErrUnavailable
			}
			return WriteGateMessage(c, g)
		}); err != nil {
			return err
		}
		var ack bool
		if err := ReadGateMessage(c, &ack); err != nil || !ack {
			return ErrUnavailable
		}
		_ = c.SetDeadline(time.Time{})
		exit := make(chan string, 1)
		t.control, t.PiExit = c, exit
		transfer = true
		go func() {
			defer close(exit)
			defer c.Close()
			var result string
			if ReadGateMessage(c, &result) == nil && result == GatePiExited {
				exit <- result
			}
		}()
		return nil
	}
}

func (t *TaskLaunch) CloseControl() {
	if t.control != nil {
		_ = t.control.Close()
	}
}
