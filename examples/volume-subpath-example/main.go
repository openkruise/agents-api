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
//
// The storage options of Create are optional flags (-storage-class,
// -access-mode, -size, -wait-success-seconds); without them the volume is
// created from the StorageClass Agents marks as default.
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
	"github.com/openkruise/agents-api/runtime"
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
	storageClass := flag.String("storage-class", "", "x-e2b-kruise-volume-storage-class header for Create; empty uses the StorageClass Agents marks as default, not the Kubernetes default class")
	accessMode := flag.String("access-mode", "", "x-e2b-kruise-volume-access-mode header for Create; empty relies on the annotations of the selected StorageClass")
	size := flag.String("size", "", "x-e2b-kruise-volume-size header for Create; empty relies on the annotations of the selected StorageClass")
	waitSuccessSeconds := flag.String("wait-success-seconds", "", "x-e2b-kruise-volume-wait-success-seconds header for Create; empty omits the header")
	flag.Parse()

	if err := run(context.Background(), *keep, storageCreateOpts(*storageClass, *accessMode, *size, *waitSuccessSeconds)); err != nil {
		log.Fatal(err)
	}
}

// storageCreateOpts turns the storage flags into the Create options: the
// Agents storage options are sent as the raw x-e2b-kruise-volume-* headers
// through WithHeaders. Only the flags that are set are sent; with none set,
// Create relies on the StorageClass Agents marks as default and its annotations.
func storageCreateOpts(storageClass, accessMode, size, waitSuccessSeconds string) []sandbox.ConnectionConfigOption {
	headers := map[string]string{}
	for header, value := range map[string]string{
		"x-e2b-kruise-volume-storage-class":        storageClass,
		"x-e2b-kruise-volume-access-mode":          accessMode,
		"x-e2b-kruise-volume-size":                 size,
		"x-e2b-kruise-volume-wait-success-seconds": waitSuccessSeconds,
	} {
		if value != "" {
			headers[header] = value
		}
	}
	if len(headers) == 0 {
		return nil
	}
	return []sandbox.ConnectionConfigOption{sandbox.WithHeaders(headers)}
}

// run executes the example and returns the first failed check, so the
// deferred cleanup runs before main exits with a non-zero status; a failed
// cleanup is reported as an error as well, so a leaked volume does not exit 0.
func run(ctx context.Context, keep bool, createOpts []sandbox.ConnectionConfigOption) (err error) {
	apiKey := envOr("E2B_API_KEY", defaultAPIKey)
	domain := envOr("E2B_DOMAIN", defaultDomain)
	// E2B_TEMPLATE is optional: when unset, a template is picked from the
	// cluster below instead of trying the official default name, which the
	// cluster may not have.
	template := os.Getenv("E2B_TEMPLATE")
	fmt.Printf("========== E2B Volume subPath Go SDK Example ==========\n")
	fmt.Printf("Config: domain=%s, template=%s, storage headers=%d\n", domain, envOr("E2B_TEMPLATE", "(auto)"), len(createOpts))

	configOpts := []sandbox.ConnectionConfigOption{
		sandbox.WithAPIKey(apiKey),
		sandbox.WithDomain(domain),
	}
	if template == "" {
		fmt.Println("\n--- No E2B_TEMPLATE set, picking a template ---")
		template = pickTemplate(ctx, sandbox.NewConnectionConfig(configOpts...), "")
		if template == "" {
			return errors.New("no template available for this API key")
		}
		fmt.Printf("    Using template %s\n", template)
	}
	volApi := sandbox.NewVolumeApi(sandbox.NewConnectionConfig(configOpts...))

	// ========== 1. Create the volume ==========
	// A per-run name: a PID may be reused by a later run, and the server could
	// then hand back the volume a previous -keep run left behind.
	volumeName := fmt.Sprintf("go-sdk-subpath-example-%d", time.Now().UnixNano())
	fmt.Printf("\n--- Creating volume: %s ---\n", volumeName)
	vol, err := volApi.Create(ctx, volumeName, createOpts...)
	if err != nil {
		return fmt.Errorf("failed to create volume: %w", err)
	}
	fmt.Printf("Created volume: id=%s, name=%s\n", vol.VolumeID, vol.Name)
	if !keep {
		defer func() {
			fmt.Println("\n--- Cleaning up ---")
			destroyed, destroyErr := volApi.Destroy(ctx, vol.VolumeID)
			fmt.Printf("Volume %s destroyed: %v (err: %v)\n", vol.VolumeID, destroyed, destroyErr)
			if destroyErr != nil {
				err = errors.Join(err, fmt.Errorf("cleanup: destroying volume %s: %w", vol.VolumeID, destroyErr))
			}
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
		return fmt.Errorf("encoding the CSI mount config: %w", err)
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
			return errors.New("no alternative template available for the sandbox")
		}
		fmt.Printf("    Retrying with template %s\n", picked)
		sb, err = createSandboxWithSubPaths(ctx, picked, metadata, configOpts)
		if err != nil {
			printCreateSandboxError(err)
			return err
		}
		template = picked
	}
	fmt.Printf("Created sandbox: %s (template %s)\n", sb.SandboxID(), template)
	if !keep {
		defer func() {
			killed, killErr := sb.Kill(ctx)
			fmt.Printf("Sandbox %s killed: %v (err: %v)\n", sb.SandboxID(), killed, killErr)
			if killErr != nil {
				err = errors.Join(err, fmt.Errorf("cleanup: killing sandbox %s: %w", sb.SandboxID(), killErr))
			}
		}()
	}

	// ========== 4. Inspect the mounts ==========
	// Each mount point is a symlink into the CSI mount root. The target ends
	// in md5(mount path), so the three mounts have three different targets;
	// which volume they expose is shown by the file checks below.
	fmt.Println("\n[1] Mount points inside the sandbox")
	if code, out, err := runInSandbox(ctx, sb, fmt.Sprintf("ls -la %s", mountRoot)); err != nil || code != 0 {
		return fmt.Errorf("listing %s: exit=%d err=%v", mountRoot, code, err)
	} else {
		for _, name := range []string{"whole", "data", "logs"} {
			if !strings.Contains(out, name+" -> ") {
				return fmt.Errorf("%s/%s is not a mounted symlink; ls output:\n%s", mountRoot, name, out)
			}
		}
	}

	// ========== 5. Write through the subPath mounts ==========
	fmt.Println("\n[2] Writing a file through each subPath mount")
	if code, _, err := runInSandbox(ctx, sb, fmt.Sprintf("echo 'hello from data' > %s/hello.txt && echo 'line from logs' > %s/app.log && echo written", mountData, mountLogs)); err != nil || code != 0 {
		return fmt.Errorf("writing through the subPath mounts: exit=%d err=%v", code, err)
	}

	// ========== 6. Read everything back through the whole-volume mount ==========
	// Both files must show up below the whole-volume mount, inside the "data"
	// and "logs" directories: the subPath mounts are the same volume. The
	// mount point is a symlink, so find gets -H to follow it; without that it
	// would list nothing. find runs without a pipe so its exit status is the
	// one checked (a trailing sort would hide a traversal error). The subPath
	// directories did not exist beforehand: the storage driver creates them
	// on demand.
	fmt.Printf("\n[3] Listing the whole volume through %s (expects data/hello.txt and logs/app.log)\n", mountWhole)
	if code, out, err := runInSandbox(ctx, sb, fmt.Sprintf("find -H %s -type f", mountWhole)); err != nil || code != 0 {
		return fmt.Errorf("listing the whole volume: exit=%d err=%v", code, err)
	} else {
		for _, rel := range []string{"data/hello.txt", "logs/app.log"} {
			if !strings.Contains(out, mountWhole+"/"+rel) {
				return fmt.Errorf("%s is not visible through the whole-volume mount; find output:\n%s", rel, out)
			}
		}
	}

	// Each file is read back through the whole-volume mount and its content
	// compared as is, including the trailing newline echo writes, so extra
	// whitespace or a missing newline counts as a difference; a listing alone
	// cannot stand in for the data.
	for _, f := range []struct{ rel, want string }{{"data/hello.txt", "hello from data\n"}, {"logs/app.log", "line from logs\n"}} {
		fmt.Printf("\n[4] Reading %s through %s\n", f.rel, mountWhole)
		if code, out, err := runInSandbox(ctx, sb, fmt.Sprintf("cat %s/%s", mountWhole, f.rel)); err != nil || code != 0 {
			return fmt.Errorf("reading %s through the whole-volume mount: exit=%d err=%v", f.rel, code, err)
		} else if out != f.want {
			return fmt.Errorf("%s reads %q through the whole-volume mount, want %q", f.rel, out, f.want)
		}
	}

	fmt.Println("\n========== Example completed ==========")
	return nil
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

// runInSandbox runs a command inside the sandbox, prints its output and
// returns the exit code with stdout. A command that could not be run at all
// returns an error; a non-zero exit is reported through the exit code, so the
// caller decides whether it is the expected outcome.
func runInSandbox(ctx context.Context, sb *sandbox.Sandbox, cmd string) (int32, string, error) {
	res, err := sb.Commands.Run(ctx, cmd)
	if err == nil {
		printCommandOutput(res.ExitCode, res.Stdout, res.Stderr)
		return res.ExitCode, res.Stdout, nil
	}
	var exitErr *runtime.CommandExitError
	if errors.As(err, &exitErr) {
		printCommandOutput(exitErr.ExitCode, exitErr.Stdout, exitErr.Stderr)
		return exitErr.ExitCode, exitErr.Stdout, nil
	}
	fmt.Printf("    Error: %v\n", err)
	return -1, "", err
}

// printCommandOutput prints the exit status and the streams of a command; a
// stdout without trailing newline gets one, so the next line starts cleanly.
func printCommandOutput(code int32, stdout, stderr string) {
	fmt.Printf("    Exit: %d, Stdout: %s", code, stdout)
	if !strings.HasSuffix(stdout, "\n") {
		fmt.Println()
	}
	if stderr != "" {
		fmt.Printf("    Stderr: %s", stderr)
		if !strings.HasSuffix(stderr, "\n") {
			fmt.Println()
		}
	}
}
