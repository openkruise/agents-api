// volume-subpath-example mounts a single volume into one sandbox three times:
// the whole volume, its "data" subPath and its "logs" subPath, each at its own
// mount path, and shows that the subPath mounts are views into the same volume.
//
// The request-level volumeMounts (sandbox.WithVolumeMounts) carry a name and a
// path only; a subPath is an Agents CSI mount extension, passed as JSON under
// the e2b.agents.kruise.io/csi-volume-config metadata key, with pvName set to
// the volume ID. The server merges every subPath into the volume's CSI path,
// so /mnt/e2b-subpath/data and /mnt/e2b-subpath/logs are directories of the
// very same volume that /mnt/e2b-subpath/whole exposes in full.
//
// Configuration comes from the environment:
//
//	E2B_API_KEY  -> API key
//	E2B_DOMAIN   -> domain
//	E2B_TEMPLATE -> template (optional; picked from the cluster when unset)
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"strings"
	"time"

	agentsv1alpha1 "github.com/openkruise/agents-api/agents/v1alpha1"
	sandbox "github.com/openkruise/agents-api/e2b"
	api "github.com/openkruise/agents-api/e2b/api"
)

const (
	defaultAPIKey = "your-apiKey"
	defaultDomain = "your.domain.com"

	// mountRoot holds the three mount points of the same volume. Paths of our
	// own, so they cannot collide with anything the template mounts by itself.
	mountRoot  = "/mnt/e2b-subpath"
	mountWhole = mountRoot + "/whole" // the volume in full
	mountData  = mountRoot + "/data"  // subPath "data"
	mountLogs  = mountRoot + "/logs"  // subPath "logs"
)

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func main() {
	keep := flag.Bool("keep", false, "keep the created volume and sandbox instead of cleaning them up")
	flag.Parse()

	ctx := context.Background()
	apiKey := envOr("E2B_API_KEY", defaultAPIKey)
	domain := envOr("E2B_DOMAIN", defaultDomain)
	// E2B_TEMPLATE is optional: when unset, a template is picked from the
	// cluster below instead of trying the official default name, which the
	// cluster may not have.
	template := os.Getenv("E2B_TEMPLATE")
	fmt.Printf("========== E2B Volume subPath Go SDK Example ==========\n")
	fmt.Printf("Config: domain=%s, template=%s\n", domain, envOr("E2B_TEMPLATE", "(auto)"))

	configOpts := []sandbox.ConnectionConfigOption{
		sandbox.WithAPIKey(apiKey),
		sandbox.WithDomain(domain),
	}
	if template == "" {
		fmt.Println("\n--- No E2B_TEMPLATE set, picking a template ---")
		template = pickTemplate(ctx, sandbox.NewConnectionConfig(configOpts...), "")
		if template == "" {
			log.Fatalf("No template available for this API key")
		}
		fmt.Printf("    Using template %s\n", template)
	}
	volApi := sandbox.NewVolumeApi(sandbox.NewConnectionConfig(configOpts...))

	// ========== 1. Create the volume ==========
	// A per-run name: a PID may be reused by a later run, and the server could
	// then hand back the volume a previous -keep run left behind.
	volumeName := fmt.Sprintf("go-sdk-subpath-example-%d", time.Now().UnixNano())
	fmt.Printf("\n--- Creating volume: %s ---\n", volumeName)
	vol, err := volApi.Create(ctx, volumeName, nil)
	if err != nil {
		log.Fatalf("Failed to create volume: %v", err)
	}
	fmt.Printf("Created volume: id=%s, name=%s\n", vol.VolumeID, vol.Name)
	if !*keep {
		defer func() {
			fmt.Println("\n--- Cleaning up ---")
			destroyed, err := volApi.Destroy(ctx, vol.VolumeID)
			fmt.Printf("Volume %s destroyed: %v (err: %v)\n", vol.VolumeID, destroyed, err)
		}()
	}

	// ========== 2. Describe the three mounts of the same volume ==========
	// Every entry names the same pvName (the volume ID); only mountPath and
	// subPath differ. An empty subPath mounts the volume root.
	csiMounts := []agentsv1alpha1.CSIMountConfig{
		{PvName: vol.VolumeID, MountPath: mountWhole},
		{PvName: vol.VolumeID, MountPath: mountData, SubPath: "data"},
		{PvName: vol.VolumeID, MountPath: mountLogs, SubPath: "logs"},
	}
	rawMounts, err := json.Marshal(csiMounts)
	if err != nil {
		log.Fatalf("Failed to encode CSI mount config: %v", err)
	}
	metadata := map[string]string{agentsv1alpha1.AnnotationCSIVolumeConfig: string(rawMounts)}

	// ========== 3. Create the sandbox with the mounts ==========
	fmt.Printf("\n--- Creating sandbox with the volume mounted at %s, %s (subPath data) and %s (subPath logs) ---\n",
		mountWhole, mountData, mountLogs)
	sb, err := createSandboxWithSubPaths(ctx, template, metadata, configOpts)
	if err != nil {
		printCreateSandboxError(err)
		// The configured template is usually the problem ("Template ... not
		// found"): pick an existing one and retry once. Volume mounts need a
		// CSI-enabled template, hence the preference for "-csi-".
		picked := pickTemplate(ctx, sandbox.NewConnectionConfig(configOpts...), template)
		if picked == "" {
			return
		}
		fmt.Printf("    Retrying with template %s\n", picked)
		sb, err = createSandboxWithSubPaths(ctx, picked, metadata, configOpts)
		if err != nil {
			printCreateSandboxError(err)
			return
		}
		template = picked
	}
	fmt.Printf("Created sandbox: %s (template %s)\n", sb.SandboxID(), template)
	if !*keep {
		defer func() {
			killed, err := sb.Kill(ctx)
			fmt.Printf("Sandbox %s killed: %v (err: %v)\n", sb.SandboxID(), killed, err)
		}()
	}

	// ========== 4. Inspect the mounts ==========
	// Each mount point is a symlink into the CSI mount root. The target ends
	// in md5(mount path), so the three mounts have three different targets;
	// which volume they expose is shown by the file checks below.
	fmt.Println("\n[1] Mount points inside the sandbox")
	runInSandbox(ctx, sb, fmt.Sprintf("ls -la %s", mountRoot))

	// ========== 5. Write through the subPath mounts ==========
	fmt.Println("\n[2] Writing a file through each subPath mount")
	runInSandbox(ctx, sb, fmt.Sprintf("echo 'hello from data' > %s/hello.txt && echo 'line from logs' > %s/app.log && echo written", mountData, mountLogs))

	// ========== 6. Read everything back through the whole-volume mount ==========
	// Both files must show up below the whole-volume mount, inside the "data"
	// and "logs" directories: the subPath mounts are the same volume. The
	// mount point is a symlink, so find gets -H to follow it; without that it
	// would list nothing. The subPath directories did not exist beforehand:
	// the storage driver creates them on demand.
	fmt.Printf("\n[3] Listing the whole volume through %s (expects data/hello.txt and logs/app.log)\n", mountWhole)
	runInSandbox(ctx, sb, fmt.Sprintf("find -H %s -type f | sort", mountWhole))

	fmt.Printf("\n[4] Reading data/hello.txt through %s\n", mountWhole)
	runInSandbox(ctx, sb, fmt.Sprintf("cat %s/data/hello.txt", mountWhole))

	fmt.Println("\n========== Example completed ==========")
}

// createSandboxWithSubPaths creates a sandbox from template carrying the CSI
// mount metadata.
func createSandboxWithSubPaths(ctx context.Context, template string, metadata map[string]string, configOpts []sandbox.ConnectionConfigOption) (*sandbox.Sandbox, error) {
	return sandbox.Create(ctx, template,
		sandbox.WithConfig(configOpts...),
		sandbox.WithTimeout(300),
		sandbox.WithMetadata(metadata),
	)
}

// printCreateSandboxError prints the create failure and, when available, the
// response body (the generated client only exposes it through the error).
func printCreateSandboxError(err error) {
	fmt.Printf("Failed to create sandbox: %v\n", err)
	var apiErr *api.GenericOpenAPIError
	if errors.As(err, &apiErr) {
		fmt.Printf("    Response body: %s\n", strings.TrimSpace(string(apiErr.Body())))
	}
}

// pickTemplate returns a template the API key may use, preferring a
// CSI-enabled one ("-csi-" in its ID) and skipping exclude, the template
// that just failed. It returns "" when none is available.
func pickTemplate(ctx context.Context, cfg *sandbox.ConnectionConfig, exclude string) string {
	templates := listTemplates(ctx, cfg)
	if len(templates) == 0 {
		return ""
	}
	fmt.Printf("    Templates available: %d\n", len(templates))
	for _, id := range templates {
		if id != exclude && strings.Contains(id, "-csi-") {
			return id
		}
	}
	for _, id := range templates {
		if id != exclude {
			return id
		}
	}
	return ""
}

// listTemplates returns the template IDs the API key can use, or nil on error.
func listTemplates(ctx context.Context, cfg *sandbox.ConnectionConfig) []string {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimSuffix(cfg.GetAPIURL(), "/")+"/templates", nil)
	if err != nil {
		fmt.Printf("    Error listing templates: %v\n", err)
		return nil
	}
	req.Header.Set("X-API-Key", cfg.APIKey)
	// http.DefaultClient has no timeout; bound the listing so an unresponsive
	// endpoint cannot hang the example.
	resp, err := (&http.Client{Timeout: 30 * time.Second}).Do(req)
	if err != nil {
		fmt.Printf("    Error listing templates: %v\n", err)
		return nil
	}
	defer resp.Body.Close()
	var templates []map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&templates); err != nil {
		fmt.Printf("    Error listing templates: HTTP %d: %v\n", resp.StatusCode, err)
		return nil
	}
	ids := make([]string, 0, len(templates))
	for _, t := range templates {
		if id, ok := t["templateID"].(string); ok {
			ids = append(ids, id)
		}
	}
	return ids
}

// runInSandbox runs a command inside the sandbox and prints its output.
func runInSandbox(ctx context.Context, sb *sandbox.Sandbox, cmd string) {
	res, err := sb.Commands.Run(ctx, cmd)
	if err != nil {
		fmt.Printf("    Error: %v\n", err)
		return
	}
	fmt.Printf("    Exit: %d, Stdout: %s", res.ExitCode, res.Stdout)
	if res.Stderr != "" {
		fmt.Printf("    Stderr: %s", res.Stderr)
	}
}
