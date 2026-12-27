package drivers

import (
	"context"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"time"
)

// StartTailscaleServe starter en letvægts userspace tailscaled + `tailscale serve --bg --https=443`,
// hvis <dataDir>/tailscale/tailscaled.state findes. Kræver ingen /dev/net/tun eller ekstra container-rettigheder
// og rører aldrig ladestyringen.
func StartTailscaleServe(ctx context.Context, dataDir string, localTargetURL string) {
	tsDir := filepath.Join(dataDir, "tailscale")
	stateFile := filepath.Join(tsDir, "tailscaled.state")
	if _, err := os.Stat(stateFile); err != nil {
		return
	}
	tsBin, err1 := exec.LookPath("tailscale")
	tsdBin, err2 := exec.LookPath("tailscaled")
	if err1 != nil || err2 != nil {
		log.Printf("Tailscale-state fundet i %s, men tailscale/tailscaled mangler i containeren", tsDir)
		return
	}

	sock := filepath.Join(tsDir, "tailscaled.sock")
	go func() {
		backoff := 2 * time.Second
		for {
			if ctx.Err() != nil {
				return
			}
			_ = os.Remove(sock)
			cmd := exec.CommandContext(ctx, tsdBin,
				"--tun=userspace-networking",
				"--state="+stateFile,
				"--socket="+sock,
				"--port=0",
			)
			if err := cmd.Start(); err != nil {
				log.Printf("Tailscale daemon start fejlede: %v", err)
			} else {
				log.Printf("Tailscale userspace daemon startet (state=%s)", stateFile)
				// Vent op til 15s på socket og konfigurer HTTPS reverse proxy mod v2
				go configureTailscaleServe(ctx, tsBin, sock, localTargetURL)
				_ = cmd.Wait()
			}
			if ctx.Err() != nil {
				return
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(backoff):
				if backoff < 30*time.Second {
					backoff *= 2
				}
			}
		}
	}()
}

func configureTailscaleServe(ctx context.Context, tsBin, sock, targetURL string) {
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		if ctx.Err() != nil {
			return
		}
		if _, err := os.Stat(sock); err == nil {
			break
		}
		time.Sleep(500 * time.Millisecond)
	}
	time.Sleep(2 * time.Second)
	// Sæt HTTPS-proxy på port 443 -> lokal EV Ledger v2
	c := exec.CommandContext(ctx, tsBin, "--socket="+sock, "serve", "--bg", "--https=443", targetURL)
	if out, err := c.CombinedOutput(); err != nil {
		log.Printf("Tailscale serve opsætning fejlede: %v (%s)", err, string(out))
		return
	}
	log.Printf("Tailscale HTTPS serve aktiv -> %s", targetURL)
}
