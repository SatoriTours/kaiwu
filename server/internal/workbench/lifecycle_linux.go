package workbench

import (
	"context"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"

	"github.com/SatoriTours/kaiwu/server/internal/executionenv"
)

type LifecycleLock struct {
	Path          string
	Device, Inode uint64
}

type LifecycleWriter struct {
	RunID, BootID, RoundID, Phase, SpecDigest string
	Owner                                     executionenv.Owner
	Lock                                      LifecycleLock
	Binding                                   executionenv.CgroupBinding
	Exit                                      *executionenv.CgroupExitReceipt
}

func (r LifecycleWriter) identity() executionenv.Identity {
	return executionenv.Identity{RunID: r.RunID, BootID: r.BootID, Unit: "kaiwu-exec-" + r.RunID + ".service"}
}

func (k LifecycleLock) valid() bool {
	return filepath.IsAbs(k.Path) && filepath.Clean(k.Path) == k.Path && filepath.Base(k.Path) == "execution.lock" && k.Inode != 0
}
func lockNode(k LifecycleLock) string { return fmt.Sprintf("%x:%x", k.Device, k.Inode) }

func (s *Store) CheckLifecycleWriter(ctx context.Context, k LifecycleLock) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !filepath.IsAbs(k.Path) || k.Inode == 0 || s.closed {
		return executionenv.ErrUnavailable
	}
	var found int
	err := s.db.QueryRowContext(ctx, "SELECT 1 FROM lifecycle_writers WHERE phase!='exited' AND (lock_path=? OR lock_node=?) LIMIT 1", k.Path, lockNode(k)).Scan(&found)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err == nil {
		return Conflict("原托管执行退出尚未确认，未交出工作区写权")
	}
	return runtimeDBError(err)
}

// Call with the original worktree flock held. The durable claim must precede
// any unit start; neither a process handle nor launch error releases it.
func (s *Store) ReserveLifecycleWriter(ctx context.Context, r LifecycleWriter) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !r.Lock.valid() || r.identity().Validate(false) != nil || r.RoundID == "" || r.Phase != "" || r.Binding != (executionenv.CgroupBinding{}) || r.Exit != nil || r.SpecDigest != "" {
		return executionenv.ErrInvalid
	}
	tx, err := s.runtimeTx(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	st, err := currentLifecycleState(ctx, tx)
	if err != nil {
		return err
	}
	t := st.Tasks[r.Owner.TaskID]
	c := st.Conversations[r.Owner.ConversationID]
	x := st.Executions[r.Owner.ExecutionID]
	if t.ID == "" || t.ProjectID != r.Owner.ProjectID || t.ConversationID != c.ID || c.TaskID != t.ID || c.ProjectID != t.ProjectID || t.ExecutionID != x.ID || x.TaskID != t.ID || x.ConversationID != c.ID ||
		x.Workspace == "" || filepath.Join(filepath.Dir(x.Workspace), "execution.lock") != r.Lock.Path ||
		ActiveRoundID(c) != r.RoundID || c.Stop.Blocks() {
		return executionenv.ErrConflict
	}
	r.Phase = "reserved"
	body, err := json.Marshal(r)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, "INSERT INTO lifecycle_writers VALUES(?,?,?,?,?,?)", r.RunID, c.ID, r.Lock.Path, lockNode(r.Lock), r.Phase, body)
	if err != nil {
		return runtimeDBError(err)
	}
	return tx.Commit()
}

func currentLifecycleState(ctx context.Context, tx *sql.Tx) (State, error) {
	var st State
	var b []byte
	if err := tx.QueryRowContext(ctx, "SELECT body FROM state WHERE id=1").Scan(&b); err != nil {
		return st, runtimeDBError(err)
	}
	return st, json.Unmarshal(b, &st)
}

func lifecycleWriter(row interface{ Scan(...any) error }) (LifecycleWriter, error) {
	var r LifecycleWriter
	var b []byte
	var id, phase string
	if err := row.Scan(&id, &phase, &b); err != nil {
		return r, err
	}
	if err := json.Unmarshal(b, &r); err != nil || r.RunID != id || r.Phase != phase {
		return LifecycleWriter{}, executionenv.ErrUnavailable
	}
	return r, nil
}

func (s *Store) LifecycleWriterForConversation(ctx context.Context, c string) (*LifecycleWriter, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil, executionenv.ErrUnavailable
	}
	r, err := lifecycleWriter(s.db.QueryRowContext(ctx, "SELECT run_id,phase,body FROM lifecycle_writers WHERE conversation_id=? AND phase!='exited'", c))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return &r, err
}

func (s *Store) advanceLifecycle(ctx context.Context, run, round, from, to string, fn func(State, *LifecycleWriter) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.runtimeTx(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	r, err := lifecycleWriter(tx.QueryRowContext(ctx, "SELECT run_id,phase,body FROM lifecycle_writers WHERE run_id=?", run))
	if err != nil {
		return runtimeDBError(err)
	}
	if r.RoundID != round || r.Phase != from {
		return executionenv.ErrConflict
	}
	st, err := currentLifecycleState(ctx, tx)
	if err != nil {
		return err
	}
	if err := fn(st, &r); err != nil {
		return err
	}
	if err := writeLifecycle(ctx, tx, r, from, to); err != nil {
		return err
	}
	return tx.Commit()
}

func writeLifecycle(ctx context.Context, tx *sql.Tx, r LifecycleWriter, from, to string) error {
	r.Phase = to
	body, err := json.Marshal(r)
	if err != nil {
		return err
	}
	n, err := tx.ExecContext(ctx, "UPDATE lifecycle_writers SET phase=?,body=? WHERE run_id=? AND phase=?", to, body, r.RunID, from)
	if err != nil {
		return runtimeDBError(err)
	}
	if count, err := n.RowsAffected(); err != nil || count != 1 {
		return executionenv.ErrConflict
	}
	return nil
}

// Bind the native inspection independently of dispatch. Even a stopped
// starting run needs an exact unit attribution before it can be cleaned up.
func (s *Store) BindLifecycleWriter(ctx context.Context, run, round string, b executionenv.CgroupBinding) error {
	return s.advanceLifecycle(ctx, run, round, "reserved", "bound", func(_ State, r *LifecycleWriter) error {
		i := b.Identity
		if i.Validate(true) != nil || r.identity().RunID != i.RunID || r.BootID != i.BootID || r.identity().Unit != i.Unit ||
			b.Group.Inode == 0 || b.Parent.Inode == 0 || b.Parent == b.Group || b.Parent.Device != b.Group.Device {
			return executionenv.ErrConflict
		}
		r.Binding = b
		return nil
	})
}

// A successful commit is single-use, even when the gate ACK is lost.
func (s *Store) CommitLifecycleWriter(ctx context.Context, run, round, digest string) error {
	d, e := hex.DecodeString(digest)
	if e != nil || len(d) != 32 {
		return executionenv.ErrInvalid
	}
	return s.advanceLifecycle(ctx, run, round, "bound", "commit-intent", func(st State, r *LifecycleWriter) error {
		c := st.Conversations[r.Owner.ConversationID]
		if ActiveRoundID(c) != round || c.Stop.Blocks() {
			return executionenv.ErrConflict
		}
		r.SpecDigest = digest
		return nil
	})
}

// Finish the writer and any matching pending stop in one SQLite commit. The
// caller must not release the original flock while this returns an error.
func (s *Store) FinishLifecycleWriter(ctx context.Context, run, round string, exit executionenv.CgroupExitReceipt) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return executionenv.ErrUnavailable
	}
	r, err := lifecycleWriter(s.db.QueryRowContext(ctx, "SELECT run_id,phase,body FROM lifecycle_writers WHERE run_id=?", run))
	if err != nil {
		return runtimeDBError(err)
	}
	if (r.Phase != "bound" && r.Phase != "commit-intent") || !exit.ValidFor(r.Binding) {
		return executionenv.ErrConflict
	}
	next := clone(s.state)
	c := next.Conversations[r.Owner.ConversationID]
	if c.Stop.Blocks() {
		if c.Stop.RoundID != round || ResolveTurnStop(&next, c.ID, round, "") != nil {
			return executionenv.ErrConflict
		}
	} else if r.RoundID != round {
		return executionenv.ErrConflict
	}
	c = next.Conversations[r.Owner.ConversationID]
	c.StopAvailable = false
	next.Conversations[c.ID] = c
	r.Exit = &exit
	return s.persistWith(next, "", "", Receipt{}, func(tx *sql.Tx) error {
		return writeLifecycle(ctx, tx, r, r.Phase, "exited")
	})
}

// Validate the intended admission against a projected successful cleanup
// without publishing it or changing the durable writer.
func (s *Store) ValidateLifecycleIntent(cmd Command, cID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := clone(s.state)
	c := st.Conversations[cID]
	if c.ID == "" {
		return Missing()
	}
	if c.Stop.Blocks() {
		if err := ResolveTurnStop(&st, c.ID, c.Stop.RoundID, ""); err != nil {
			return err
		}
	}
	_, err := apply(&st, cmd)
	return err
}
