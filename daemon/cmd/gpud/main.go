// Command gpud is the GPUBuddy host daemon CLI.
package main

import (
	"flag"
	"fmt"
	"os"

	"github.com/jashndx/GPUBuddy/daemon/internal/runner"
	"github.com/jashndx/GPUBuddy/daemon/internal/ttl"
	"github.com/jashndx/GPUBuddy/daemon/internal/ui"
)

const version = "0.6.0"

func main() {
	// Launching gpud with no arguments (e.g., double-clicking gpud.exe) opens the Host GUI.
	if len(os.Args) < 2 {
		if err := ui.Run(true); err != nil {
			fmt.Fprintf(os.Stderr, "Error: %v\n", err)
			os.Exit(1)
		}
		return
	}

	var err error
	switch os.Args[1] {
	case "ui", "gui":
		err = cmdUI(os.Args[2:])
	case "share":
		err = cmdShare(os.Args[2:])
	case "status":
		err = runner.Status()
	case "kill":
		err = runner.Kill()
	case "version", "-v", "--version":
		fmt.Printf("gpud v%s\n", version)
	case "help", "-h", "--help":
		printUsage()
	default:
		fmt.Fprintf(os.Stderr, "Unknown command: %s\n\n", os.Args[1])
		printUsage()
		os.Exit(2)
	}

	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}
}

func cmdShare(args []string) error {
	fs := flag.NewFlagSet("share", flag.ContinueOnError)
	ttlStr := fs.String("ttl", "2h", "Session TTL duration (e.g., 30m, 2h, 1h30m, 1d; max 7d)")
	gpu := fs.String("gpu", "0", "NVIDIA GPU device index to share")
	noGPU := fs.Bool("no-gpu", false, "Run without NVIDIA GPU passthrough (CPU-only testing mode)")
	mem := fs.String("mem", "16g", "Container memory limit (e.g., 8g, 16g)")
	shm := fs.String("shm", "2g", "Container /dev/shm size for PyTorch DataLoader")
	cpus := fs.String("cpus", "", "Optional CPU limit (e.g., 4 or 2.5)")
	wipe := fs.Bool("wipe", false, "Delete the host workspace directory on exit (kept by default)")
	image := fs.String("image", runner.DefaultImage, "Runtime Docker image to launch")
	noTunnel := fs.Bool("no-tunnel", false, "Skip cloudflared quick tunnel (local loopback testing only)")

	if err := fs.Parse(args); err != nil {
		return err
	}

	parsedTTL, err := ttl.Parse(*ttlStr)
	if err != nil {
		return err
	}
	if err := runner.ValidateMemoryArg("mem", *mem); err != nil {
		return err
	}
	if err := runner.ValidateMemoryArg("shm", *shm); err != nil {
		return err
	}

	return runner.Share(runner.ShareOptions{
		TTL:      parsedTTL,
		GPU:      *gpu,
		NoGPU:    *noGPU,
		Memory:   *mem,
		ShmSize:  *shm,
		CPUs:     *cpus,
		Wipe:     *wipe,
		Image:    *image,
		NoTunnel: *noTunnel,
	})
}

func cmdUI(args []string) error {
	fs := flag.NewFlagSet("ui", flag.ContinueOnError)
	noOpen := fs.Bool("no-open", false, "Do not automatically open the default browser")
	if err := fs.Parse(args); err != nil {
		return err
	}
	return ui.Run(!*noOpen)
}

func printUsage() {
	fmt.Println(`gpud - GPUBuddy Host Daemon

Usage:
  gpud                  Open the local Host GUI (same as 'gpud ui')
  gpud ui [--no-open]   Open the clean local Host GUI in your browser
  gpud share [flags]    Launch an isolated GPU session and print its Join Code
  gpud status           Show the active session status and remaining TTL
  gpud kill             Terminate the active session, tunnel, and GPU container
  gpud version          Print version information

Examples:
  gpud ui
  gpud share --ttl 2h --gpu 0 --mem 16g --shm 2g
  gpud share --ttl 45m --gpu 0 --wipe`)
}
