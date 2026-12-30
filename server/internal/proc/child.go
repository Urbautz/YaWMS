package proc

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"sync"
	"time"
)

// childStartTimeout bounds how long a Child may take to start and get bound.
const childStartTimeout = 10 * time.Second

// Child is a running Child process as its parent sees it (Mum: one per
// session; Dad: one per job), with the control channel to it (msg.go).
type Child struct {
	ID     string
	Token  string // secret: shared only with the Child (bind)
	Socket string // where it serves HTTP; set once StartChild returns
	Log    *slog.Logger

	cmd   *exec.Cmd
	stdin io.WriteCloser
	msgs  chan Message
	done  chan struct{} // closed when the process has exited

	mu  sync.Mutex // guards enc
	enc *json.Encoder
}

// StartChild starts a Child, waits until it serves, and binds it with bind
// (Kind, PrincipalID and, for a logged-in session, the user; StartChild sets
// Type and Token). onExit runs once the process has exited, also if
// StartChild fails after it started.
func StartChild(ctx context.Context, exe string, bind Message, log *slog.Logger, onExit func()) (*Child, error) {
	c := &Child{ID: NewID(6), Token: NewID(32), msgs: make(chan Message, 4), done: make(chan struct{})}
	bind.Type, bind.Token = MsgBind, c.Token
	c.Log = log.With("child", c.ID)
	c.cmd = exec.Command(exe, "child", "-id", c.ID)
	c.cmd.Stderr = os.Stderr // the Child's log, tagged with role=child and its id
	stdin, err := c.cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := c.cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	c.stdin, c.enc = stdin, json.NewEncoder(stdin)
	if err := c.cmd.Start(); err != nil {
		return nil, fmt.Errorf("start Child: %w", err)
	}

	go func() {
		sc := bufio.NewScanner(stdout)
		for sc.Scan() {
			var m Message
			if err := json.Unmarshal(sc.Bytes(), &m); err != nil {
				c.Log.Warn("invalid control message from Child", "err", err)
				continue
			}
			select {
			case c.msgs <- m:
			default:
				c.Log.Debug("control message from Child", "type", m.Type)
			}
		}
		// All reads are done, so Wait may run now (os/exec rule).
		err := c.cmd.Wait()
		close(c.done)
		if err != nil {
			c.Log.Warn("Child exited", "childPid", c.cmd.Process.Pid, "err", err)
		} else {
			c.Log.Info("Child exited", "childPid", c.cmd.Process.Pid)
		}
		onExit()
	}()

	ctx, cancel := context.WithTimeout(ctx, childStartTimeout)
	defer cancel()
	ready, err := c.Await(ctx, MsgReady)
	if err != nil {
		c.Kill()
		return nil, err
	}
	c.Socket = ready.Socket
	if err := c.Send(bind); err != nil {
		c.Kill()
		return nil, err
	}
	if _, err := c.Await(ctx, MsgBound); err != nil {
		c.Kill()
		return nil, err
	}
	c.Log.InfoContext(ctx, "Child started", "childPid", c.cmd.Process.Pid, "kind", bind.Kind,
		"principal", bind.PrincipalID, "user", bind.Username)
	return c, nil
}

// Await returns the next message of the type typ; others are logged.
func (c *Child) Await(ctx context.Context, typ string) (Message, error) {
	take := func(m Message) bool {
		if m.Type != typ {
			c.Log.Warn("unexpected control message from Child", "type", m.Type, "waitingFor", typ)
		}
		return m.Type == typ
	}
	for {
		select {
		case m := <-c.msgs:
			if take(m) {
				return m, nil
			}
		case <-c.done:
			// What it sent before it exited still counts.
			for {
				select {
				case m := <-c.msgs:
					if take(m) {
						return m, nil
					}
					continue
				default:
				}
				return Message{}, fmt.Errorf("child exited while waiting for %q", typ)
			}
		case <-ctx.Done():
			return Message{}, fmt.Errorf("waiting for %q from Child: %w", typ, ctx.Err())
		}
	}
}

// Send sends m to the Child.
func (c *Child) Send(m Message) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.enc.Encode(m); err != nil {
		return fmt.Errorf("control channel to Child: %w", err)
	}
	return nil
}

// Alive reports whether the process has not exited.
func (c *Child) Alive() bool {
	select {
	case <-c.done:
		return false
	default:
		return true
	}
}

// Kill ends the process at once.
func (c *Child) Kill() { _ = c.cmd.Process.Kill() }

// Shutdown asks the Child to finish its open requests within grace, and
// kills it if it has not exited shortly after. It returns once it has exited.
func (c *Child) Shutdown(grace time.Duration) {
	if !c.Alive() {
		return
	}
	if err := c.Send(Message{Type: MsgShutdown, GraceMs: grace.Milliseconds()}); err != nil {
		c.Log.Debug("shutdown message not delivered", "err", err)
	}
	_ = c.stdin.Close() // EOF: the Child stops even if it missed the message
	select {
	case <-c.done:
	case <-time.After(grace + 2*time.Second):
		c.Log.Warn("Child did not stop in time; killing it")
		c.Kill()
		<-c.done
	}
}
