// Command portwell is the Portwell file server.
package main

import (
	"flag"
	"fmt"
	"net/http"
	"os"
	"time"

	"github.com/kardianos/service"

	"github.com/rhisijmuiden/portwell/internal/config"
	"github.com/rhisijmuiden/portwell/internal/svc"
	"github.com/rhisijmuiden/portwell/internal/version"
)

const usage = `Portwell %s - open-source file server

Usage:
  portwell [run] [--config FILE]       Run in the foreground (or under a service manager)
  portwell service <action> [--config FILE]
                                       Manage the system service: install, uninstall,
                                       start, stop, restart, status
  portwell reset-token [--config FILE] Generate a new admin sign-in token
  portwell reset-ip-rules [--config FILE]
                                       Remove all IP access rules (if you locked yourself out)
  portwell healthcheck [--url URL]     Exit 0 when the server answers (Docker HEALTHCHECK)
  portwell version                     Print version information

Default config file: %s
`

func main() {
	args := os.Args[1:]
	cmd := "run"
	if len(args) > 0 && args[0] != "" && args[0][0] != '-' {
		cmd, args = args[0], args[1:]
	}
	switch cmd {
	case "run":
		fs := flag.NewFlagSet("run", flag.ExitOnError)
		cfg := fs.String("config", config.DefaultPath(), "config file")
		fs.Parse(args)
		s, _, err := svc.NewService(*cfg)
		exitOn(err)
		exitOn(s.Run())
	case "service":
		if len(args) == 0 {
			fail("service: missing action (install, uninstall, start, stop, restart, status)")
		}
		action := args[0]
		fs := flag.NewFlagSet("service", flag.ExitOnError)
		cfg := fs.String("config", config.DefaultPath(), "config file")
		fs.Parse(args[1:])
		s, _, err := svc.NewService(*cfg)
		exitOn(err)
		if action == "status" {
			st, err := s.Status()
			exitOn(err)
			fmt.Println(map[service.Status]string{service.StatusRunning: "running", service.StatusStopped: "stopped"}[st])
			return
		}
		exitOn(service.Control(s, action))
		fmt.Printf("service %s: ok\n", action)
	case "reset-token":
		fs := flag.NewFlagSet("reset-token", flag.ExitOnError)
		cfg := fs.String("config", config.DefaultPath(), "config file")
		fs.Parse(args)
		exitOn(svc.ResetToken(*cfg))
	case "reset-ip-rules":
		fs := flag.NewFlagSet("reset-ip-rules", flag.ExitOnError)
		cfg := fs.String("config", config.DefaultPath(), "config file")
		fs.Parse(args)
		exitOn(svc.ResetIPRules(*cfg))
	case "healthcheck":
		fs := flag.NewFlagSet("healthcheck", flag.ExitOnError)
		url := fs.String("url", "http://127.0.0.1:8080/api/v1/health", "health URL")
		fs.Parse(args)
		c := &http.Client{Timeout: 3 * time.Second}
		resp, err := c.Get(*url)
		if err != nil || resp.StatusCode != http.StatusOK {
			os.Exit(1)
		}
	case "version", "--version", "-v":
		i := version.Get()
		fmt.Printf("portwell %s (commit %s, built %s, %s, %s/%s)\n", i.Version, i.Commit, i.BuildDate, i.GoVersion, i.OS, i.Arch)
	case "help", "--help", "-h":
		fmt.Printf(usage, version.Version, config.DefaultPath())
	default:
		fmt.Fprintf(os.Stderr, usage, version.Version, config.DefaultPath())
		os.Exit(2)
	}
}

func exitOn(err error) {
	if err != nil {
		fail(err.Error())
	}
}

func fail(msg string) {
	fmt.Fprintln(os.Stderr, "portwell:", msg)
	os.Exit(1)
}
