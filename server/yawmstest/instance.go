package yawmstest

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"time"

	"go.mongodb.org/mongo-driver/v2/mongo"

	"github.com/Urbautz/YaWMS/server/internal/proc"
)

// instance is a yawms instance (Dad, which starts Mum) on a test database.
type instance struct {
	URL  string
	cmd  *exec.Cmd
	log  *os.File
	done chan struct{}
	err  error // of the Dad process, once done is closed
}

// startInstance runs `yawms dad` on database at addr (host:port), logging
// to logPath. The environment is the runner's, with the database, the
// address and the configuration file set. It waits until Mum answers.
func startInstance(ctx context.Context, exe, envFile, mongoURI, database, addr, logPath string) (*instance, error) {
	// A port in use would let the instance fail, or a request reach
	// another YaWMS.
	l, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("port %s is in use (choose another with -port): %w", addr, err)
	}
	l.Close()

	f, err := os.Create(logPath)
	if err != nil {
		return nil, err
	}
	cmd := exec.Command(exe, "dad")
	cmd.Env = append(os.Environ(), "YAWMS_MONGO_DB="+database, "YAWMS_HTTP_ADDR="+addr, "YAWMS_MONGO_URI="+mongoURI)
	if envFile != "" {
		cmd.Env = append(cmd.Env, "YAWMS_ENV_FILE="+envFile)
	}
	cmd.Stdout, cmd.Stderr = f, f
	cmd.SysProcAttr = instanceAttr()
	if err := cmd.Start(); err != nil {
		f.Close()
		return nil, fmt.Errorf("start %s: %w", exe, err)
	}
	in := &instance{URL: "http://" + addr, cmd: cmd, log: f, done: make(chan struct{})}
	go func() {
		in.err = cmd.Wait()
		close(in.done)
	}()

	// Mum answers every path; an anonymous session gets the login page.
	deadline := time.Now().Add(60 * time.Second)
	client := &http.Client{Timeout: 2 * time.Second}
	for {
		select {
		case <-in.done:
			return nil, fmt.Errorf("yawms dad ended at the start (%v); see %s", in.err, logPath)
		case <-ctx.Done():
			in.kill()
			return nil, ctx.Err()
		case <-time.After(250 * time.Millisecond):
		}
		resp, err := client.Get(in.URL + "/")
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode < 500 {
				return in, nil
			}
		}
		if time.Now().After(deadline) {
			in.kill()
			return nil, fmt.Errorf("the instance does not answer at %s after 60 s; see %s", in.URL, logPath)
		}
	}
}

// stop stops Dad, Mum and the Children as `yawms stop` does (the stop flag
// in sys.process of the test database), waits until they are gone, and
// kills Dad if it does not end.
func (in *instance) stop(db *mongo.Database, heartbeatTimeout time.Duration) error {
	defer in.log.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	host, err := proc.Host()
	if err != nil {
		in.kill()
		return err
	}
	if _, err := proc.RequestStop(ctx, db); err != nil {
		in.kill()
		return fmt.Errorf("stop the instance: %w", err)
	}
	for {
		recs, err := proc.List(ctx, db)
		if err != nil {
			in.kill()
			return fmt.Errorf("stop the instance: %w", err)
		}
		running := 0
		for _, r := range recs {
			if gone, _ := r.Gone(time.Now(), heartbeatTimeout, host); !gone {
				running++
			}
		}
		if running == 0 {
			break
		}
		select {
		case <-ctx.Done():
			in.kill()
			return errors.New("the instance did not stop within 90 s; Dad was killed, Mum may still run")
		case <-time.After(500 * time.Millisecond):
		}
	}
	select {
	case <-in.done:
	case <-time.After(10 * time.Second):
		in.kill()
	}
	return nil
}

func (in *instance) kill() {
	if in.cmd.Process != nil {
		_ = in.cmd.Process.Kill()
	}
}
