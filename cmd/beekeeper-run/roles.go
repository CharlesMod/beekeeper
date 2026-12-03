package main

import (
	"bufio"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"

	"github.com/CharlesMod/bees/caste"
)

// flyRoles runs each of the bee's roles as its own flight, at once: this
// same binary re-run with -role R and its own state folder <state>/R, the
// other flags passed on. A child's output goes to <state>/R/flight.log and
// to our stdout behind "[R] ". Each child's exit is the event (a wait on
// it); we end when all have, with the worst code. SIGINT and SIGTERM are
// forwarded to every child.
func flyRoles(c conf, spec string, fs *flag.FlagSet) int {
	var roles []string
	if spec == "all" {
		b, err := caste.Load(c.Bee)
		if err != nil {
			fmt.Fprintln(os.Stderr, "beekeeper-run: her folder:", err)
			return Fell
		}
		for _, r := range b.Roles {
			roles = append(roles, r.Name)
		}
	} else {
		for _, r := range strings.Split(spec, ",") {
			if r = strings.TrimSpace(r); r != "" {
				roles = append(roles, r)
			}
		}
	}
	if len(roles) == 0 {
		fmt.Fprintln(os.Stderr, "beekeeper-run: -roles names no role")
		return Fell
	}
	state := c.State
	if state == "" {
		b, err := caste.Load(c.Bee)
		if err != nil {
			fmt.Fprintln(os.Stderr, "beekeeper-run: her folder:", err)
			return Fell
		}
		home, _ := os.UserHomeDir()
		state = filepath.Join(home, ".local/share/beekeeper/bees", b.Name)
	}
	exe, err := os.Executable()
	if err != nil {
		fmt.Fprintln(os.Stderr, "beekeeper-run:", err)
		return Fell
	}
	// The flags given on the command line pass on, but for the ones a
	// child sets for itself.
	var pass []string
	fs.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "roles", "role", "state", "dir", "standin":
			return
		case "body":
			for _, b := range c.Bodies {
				pass = append(pass, "-body="+b)
			}
		case "memory":
			if c.MemoryOff {
				pass = append(pass, "-memory=off")
			}
		default:
			pass = append(pass, "-"+f.Name+"="+f.Value.String())
		}
	})

	sigs := make(chan os.Signal, 4)
	signal.Notify(sigs, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(sigs)

	var (
		mu    sync.Mutex
		out   = os.Stdout
		kids  = map[int]*exec.Cmd{}
		wg    sync.WaitGroup
		codes = make([]int, len(roles))
	)
	say := func(format string, a ...any) {
		mu.Lock()
		fmt.Fprintf(out, format+"\n", a...)
		mu.Unlock()
	}
	for i, role := range roles {
		dir := filepath.Join(state, role)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			say("[%s] cannot make its folder: %v", role, err)
			codes[i] = Fell
			continue
		}
		if state != "" {
			if b, err := os.ReadFile(filepath.Join(state, "run.json")); err == nil {
				os.WriteFile(filepath.Join(dir, "run.json"), b, 0o600)
			}
		}
		logf, err := os.Create(filepath.Join(dir, "flight.log"))
		if err != nil {
			say("[%s] cannot open its log: %v", role, err)
			codes[i] = Fell
			continue
		}
		pr, pw, err := os.Pipe()
		if err != nil {
			logf.Close()
			codes[i] = Fell
			continue
		}
		args := append([]string{"-role=" + role, "-state=" + dir}, pass...)
		if c.Standin != "" {
			// a role's own script, X.<role>.json beside X.json, when there is one
			script := c.Standin
			own := strings.TrimSuffix(c.Standin, ".json") + "." + role + ".json"
			if _, err := os.Stat(own); err == nil {
				script = own
			}
			args = append(args, "-standin="+script)
		}
		cmd := exec.Command(exe, args...)
		cmd.Stdout, cmd.Stderr = pw, pw
		if err := cmd.Start(); err != nil {
			say("[%s] cannot start: %v", role, err)
			pw.Close()
			pr.Close()
			logf.Close()
			codes[i] = Fell
			continue
		}
		pw.Close() // the child holds the only write end: its end is the EOF
		mu.Lock()
		kids[cmd.Process.Pid] = cmd
		mu.Unlock()
		say("== %s started: pid %d, state %s", role, cmd.Process.Pid, dir)
		wg.Add(1)
		go func(i int, role string, cmd *exec.Cmd, pr *os.File, logf *os.File) {
			defer wg.Done()
			pid := cmd.Process.Pid
			// its output is read as it comes, to EOF: a full pipe would stall it
			read := make(chan struct{})
			go func() {
				defer close(read)
				rd := bufio.NewReader(pr)
				for {
					line, e := rd.ReadString('\n')
					if line != "" {
						logf.WriteString(line)
						say("[%s] %s", role, strings.TrimRight(line, "\n"))
					}
					if e != nil {
						if e != io.EOF {
							say("[%s] log read: %v", role, e)
						}
						return
					}
				}
			}()
			err := cmd.Wait() // its exit
			code := 0
			if err != nil {
				code = Fell
				if ee, ok := err.(*exec.ExitError); ok {
					code = ee.ExitCode()
					if code < 0 { // killed by a signal
						code = Fell
					}
				}
			}
			mu.Lock()
			delete(kids, pid)
			mu.Unlock()
			<-read // the pipe's EOF: all it said is in
			pr.Close()
			logf.Close()
			codes[i] = code
			say("== %s ended: pid %d, exit %d", role, pid, code)
		}(i, role, cmd, pr, logf)
	}

	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	for {
		select {
		case s := <-sigs:
			mu.Lock()
			for _, k := range kids {
				k.Process.Signal(s)
			}
			mu.Unlock()
		case <-done:
			// the worst: a role that fell (or failed otherwise) over one that
			// rests (75, owed), over one that is done (0)
			rank := func(c int) int {
				switch c {
				case 0:
					return 0
				case 75:
					return 1
				}
				return 2
			}
			worst := 0
			for _, k := range codes {
				if rank(k) > rank(worst) {
					worst = k
				}
			}
			say("== all %d roles ended, exit %d", len(roles), worst)
			return worst
		}
	}
}
