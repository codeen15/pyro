package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"github.com/codeen15/pyro/internal/version"
	"github.com/codeen15/pyro/pkg/engine/agent"
	"github.com/codeen15/pyro/pkg/engine/load"
	"github.com/codeen15/pyro/pkg/engine/plugin"
)

func agentCmd() *cobra.Command {
	var (
		host, token, name, certFile, keyFile string
		connect                              string
		port, maxVUs                         int
		insecure                             bool
	)
	cmd := &cobra.Command{
		Use:   "agent",
		Short: "Run a load agent for distributed tests",
		Long: "Waits for a controller (pyro load --agent, or pyro serve --agent) to send it a share\n" +
			"of a load test, runs it and streams metrics back. One test at a time.\n\n" +
			"Controllers must present the agent token. Without --token (or PYRO_AGENT_TOKEN)\n" +
			"a random token is generated and printed. Plugins used by the test must be\n" +
			"installed and approved on the agent too.\n\n" +
			"In a container, the environment can configure it instead of flags:\n" +
			"PYRO_AGENT_TOKEN, PYRO_AGENT_CONNECT, and PYRO_MODE=agent to run it from the\n" +
			"image's default command.",
		Example: "  pyro agent --token s3cret\n  pyro agent --port 7979 --tls-cert cert.pem --tls-key key.pem\n" +
			"  pyro agent --connect https://controller.example.com:7980 --token s3cret   # behind NAT: dial out",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if token == "" {
				token = os.Getenv("PYRO_AGENT_TOKEN")
			}
			if connect == "" {
				connect = os.Getenv("PYRO_AGENT_CONNECT")
			}
			generated := token == ""
			if generated {
				token = randomToken()
			}
			if name == "" {
				name, _ = os.Hostname()
			}
			if (certFile == "") != (keyFile == "") {
				return errors.New("--tls-cert and --tls-key go together")
			}
			srv := &agent.Server{Token: token, Name: name, Version: version.Version, MaxVUs: maxVUs, Logf: func(f string, a ...any) {
				fmt.Printf("%s  %s\n", time.Now().Format("15:04:05"), fmt.Sprintf(f, a...))
			}}
			parent := cmd.Context()
			if parent == nil {
				parent = context.Background()
			}
			ctx, stop := signal.NotifyContext(parent, os.Interrupt, syscall.SIGTERM)
			defer stop()
			if srv.Plugins = openPlugins(); srv.Plugins != nil {
				defer srv.Plugins.Close()
				defer watchPlugins(ctx, srv.Plugins)()
				// Revocations reach agents too: an agent with catalogue
				// sources configured checks its own plugins.
				srcs, err := plugin.SourcesFromEnv(os.Getenv)
				if err != nil {
					return err
				}
				startPluginChecks(ctx, srv.Plugins, srcs)
			}
			if connect != "" {
				if generated {
					return errors.New("connecting out (--connect or PYRO_AGENT_CONNECT) needs the agent token: pass --token or set PYRO_AGENT_TOKEN")
				}
				fmt.Printf("Pyro agent %s (%s)\n  connecting to %s\n\n", version.Version, name, connect)
				return srv.Connect(ctx, connect, insecure)
			}
			ln, err := net.Listen("tcp", net.JoinHostPort(host, fmt.Sprint(port)))
			if err != nil {
				return err
			}
			hs := &http.Server{Handler: srv.Handler(), ReadHeaderTimeout: 10 * time.Second}
			scheme := "http"
			if certFile != "" {
				scheme = "https"
			}
			fmt.Printf("Pyro agent %s (%s)\n  listening  %s://%s\n", version.Version, name, scheme, ln.Addr())
			if generated {
				fmt.Printf("  token      %s\n", token)
			}
			if certFile == "" && !isLoopback(host) {
				fmt.Println("  note       plain HTTP: the token and test data travel unencrypted; use --tls-cert/--tls-key on untrusted networks")
			}
			fmt.Printf("\nUse it with: pyro load <test> --agent <this-host>:%d --agent-token <token>\n\n", ln.Addr().(*net.TCPAddr).Port)

			errc := make(chan error, 1)
			go func() {
				if certFile != "" {
					errc <- hs.ServeTLS(ln, certFile, keyFile)
				} else {
					errc <- hs.Serve(ln)
				}
			}()
			select {
			case err := <-errc:
				return err
			case <-ctx.Done():
			}
			sctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			return hs.Shutdown(sctx)
		},
	}
	f := cmd.Flags()
	f.StringVar(&host, "host", "0.0.0.0", "address to bind")
	f.IntVarP(&port, "port", "p", 7979, "port to listen on")
	f.StringVar(&token, "token", "", "token controllers must present (default: $PYRO_AGENT_TOKEN, else random)")
	f.StringVar(&name, "name", "", "name shown in results (default: hostname)")
	f.IntVar(&maxVUs, "max-vus", load.DefaultMaxVUs, "refuse segments that need more VUs than this")
	f.StringVar(&certFile, "tls-cert", "", "serve TLS with this certificate (controllers use https://host:port)")
	f.StringVar(&keyFile, "tls-key", "", "TLS private key")
	f.StringVar(&connect, "connect", "", "dial out to a controller's agent listener (host:port or URL) instead of listening (default: $PYRO_AGENT_CONNECT)")
	f.BoolVar(&insecure, "insecure", false, "with --connect: skip TLS certificate verification")
	return cmd
}

// runAgentMode runs `pyro agent` for `pyro serve` when PYRO_MODE=agent, so
// the image's default command can start an agent configured only by the
// environment (for platforms whose command field can't run the binary).
func runAgentMode(cmd *cobra.Command) error {
	a := agentCmd()
	a.SetContext(cmd.Context())
	a.SetOut(cmd.OutOrStdout())
	a.SetErr(cmd.ErrOrStderr())
	return a.RunE(a, nil)
}

// connectAgents checks every agent (token, protocol, availability) in
// parallel and returns them as load workers.
func connectAgents(addrs []string, token string, insecure bool) ([]load.Worker, []*agent.Info, error) {
	if token == "" {
		token = os.Getenv("PYRO_AGENT_TOKEN")
	}
	if token == "" {
		return nil, nil, errors.New("agents need a token: pass --agent-token or set PYRO_AGENT_TOKEN")
	}
	workers := make([]load.Worker, len(addrs))
	infos := make([]*agent.Info, len(addrs))
	errs := make([]error, len(addrs))
	var wg sync.WaitGroup
	for i, a := range addrs {
		c := agent.NewClient(strings.TrimSpace(a), token, insecure)
		workers[i] = c
		wg.Add(1)
		go func() {
			defer wg.Done()
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			in, err := c.Info(ctx)
			switch {
			case err != nil:
				errs[i] = fmt.Errorf("agent %s: %w", c.Name(), err)
			case in.Protocol != agent.Protocol:
				errs[i] = fmt.Errorf("agent %s speaks protocol %d, this controller %d: use the same Pyro version", c.Name(), in.Protocol, agent.Protocol)
			case in.Busy:
				errs[i] = fmt.Errorf("agent %s is busy with another test", c.Name())
			}
			infos[i] = in
		}()
	}
	wg.Wait()
	if err := errors.Join(errs...); err != nil {
		return nil, nil, err
	}
	if v := infos[0].Version; v != version.Version {
		slog.Warn("agent version differs from this controller", "agent", infos[0].Name, "version", v, "controller", version.Version)
	}
	return workers, infos, nil
}

// startAgentListener serves an agent hub on addr (for agents that connect
// out), separate from the UI so the UI can stay on loopback. attach, when
// set, gets the hub before it serves.
func startAgentListener(addr, token string, attach func(*agent.Hub)) (*agent.Hub, func(), error) {
	if token == "" {
		token = os.Getenv("PYRO_AGENT_TOKEN")
	}
	if token == "" {
		return nil, nil, errors.New("--agent-listen needs an agent token: pass --agent-token or set PYRO_AGENT_TOKEN")
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, nil, err
	}
	hub := agent.NewHub(token)
	if attach != nil {
		attach(hub)
	}
	hs := &http.Server{Handler: hub.Handler(), ReadHeaderTimeout: 10 * time.Second}
	go hs.Serve(ln)
	fmt.Printf("  agents     connect with: pyro agent --connect <this-host>:%d --token <agent token>\n", ln.Addr().(*net.TCPAddr).Port)
	return hub, func() { hs.Close() }, nil
}
