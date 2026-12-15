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

	api "github.com/openkruise/agents-api/e2b/api"
	"github.com/openkruise/agents-api/runtime"

	sandbox "github.com/openkruise/agents-api/e2b"
)

const (
	// Defaults can be overridden via environment variables so a prebuilt
	// binary can be pointed at any environment without recompiling:
	//
	//	E2B_API_KEY        -> apiKey
	//	E2B_DOMAIN         -> domain
	//	E2B_TEMPLATE       -> template (optional; picked from the cluster when unset)
	defaultAPIKey = "your-apiKey"
	defaultDomain = "your.domain.com"
	// mountPath is where the volume is mounted inside the sandbox. A path of
	// our own, so it cannot collide with anything the template mounts by itself.
	mountPath = "/mnt/e2b-volume"
	// mountPathB mounts a second volume next to the first one, to show that
	// each mount is isolated to its own volume.
	mountPathB = mountPath + "-b"
	// csiMountRoot is where the CSI driver exposes the volume mounts inside
	// the sandbox: each mount path is a symlink into this directory.
	csiMountRoot = "/run/csi/mount-root/"
)

// envOr returns the value of the environment variable key, or fallback when
// unset or empty.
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
	checkAuth := flag.Bool("check-auth", false, "also check that an invalid API key is rejected with 401; a cluster with API key authentication disabled handles it as an anonymous user instead")
	flag.Parse()

	if err := run(context.Background(), *keep, *checkAuth, storageCreateOpts(*storageClass, *accessMode, *size, *waitSuccessSeconds)); err != nil {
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

// run executes the example and returns the first failed check, so the deferred
// cleanup in this function runs before main exits with a non-zero status;
// log.Fatal inside would skip it and leak the volumes. A failed cleanup is
// reported as an error as well, so a leaked volume does not exit 0 either.
func run(ctx context.Context, keep, checkAuth bool, createOpts []sandbox.ConnectionConfigOption) (err error) {
	apiKey := envOr("E2B_API_KEY", defaultAPIKey)
	domain := envOr("E2B_DOMAIN", defaultDomain)
	// E2B_TEMPLATE is optional: when unset, a template is picked from the
	// cluster below instead of trying the official default name, which the
	// cluster may not have.
	template := os.Getenv("E2B_TEMPLATE")
	volumeName := fmt.Sprintf("go-sdk-example-%d", time.Now().UnixNano())

	fmt.Println("========== E2B Volume Go SDK Example ==========")
	fmt.Printf("Config: domain=%s, template=%s, storage headers=%d\n", domain, envOr("E2B_TEMPLATE", "(auto)"), len(createOpts))

	// ========== 1. Connection Configuration ==========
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

	// ========== 2. Volume control plane ==========
	volApi := sandbox.NewVolumeApi(sandbox.NewConnectionConfig(configOpts...))

	fmt.Println("\n--- Listing existing volumes ---")
	if err := listVolumes(ctx, volApi); err != nil {
		return err
	}

	// Error mapping on the control plane: a missing volume is a
	// *VolumeNotFoundError, and with -check-auth a wrong API key an
	// *AuthenticationError (HTTP 401).
	fmt.Println("\n--- Control plane error mapping ---")
	if err := demonstrateControlPlaneErrors(ctx, volApi, configOpts, checkAuth); err != nil {
		return err
	}

	fmt.Printf("\n--- Creating volume: %s ---\n", volumeName)
	vol, err := volApi.Create(ctx, volumeName, createOpts...)
	if err != nil {
		return fmt.Errorf("failed to create volume: %w", err)
	}
	fmt.Printf("Created volume: id=%s, name=%s, domain=%q\n", vol.VolumeID, vol.Name, vol.Domain)

	// Register the cleanup right after the Create succeeded, before any
	// check on the volume can fail, so the volume is destroyed even when
	// the GetInfo below times out or disagrees. volB joins the same cleanup
	// once created.
	var volB *sandbox.Volume
	if !keep {
		defer func() {
			fmt.Println("\n--- Cleaning up ---")
			for _, v := range []*sandbox.Volume{vol, volB} {
				if v == nil {
					continue
				}
				destroyed, destroyErr := volApi.Destroy(ctx, v.VolumeID)
				fmt.Printf("Volume %s destroyed: %v (err: %v)\n", v.VolumeID, destroyed, destroyErr)
				if destroyErr != nil {
					// Still try the next volume, but fail the run.
					err = errors.Join(err, fmt.Errorf("cleanup: destroying volume %s: %w", v.VolumeID, destroyErr))
				}
			}
		}()
	}

	// VolumeApi.GetInfo returns the VolumeAndToken (id + name + token + domain)
	// that VolumeApi.Connect resolves through the same GET /volumes/{id} call.
	if info, err := volApi.GetInfo(ctx, vol.VolumeID); err != nil {
		return fmt.Errorf("GetInfo after Create: %w", err)
	} else {
		if info.VolumeID != vol.VolumeID || info.Name != vol.Name {
			return fmt.Errorf("GetInfo returned id=%s name=%s, want id=%s name=%s", info.VolumeID, info.Name, vol.VolumeID, vol.Name)
		}
		// The token is a credential: print only whether it is present.
		fmt.Printf("GetInfo: id=%s, name=%s, token-present=%t, domain=%q\n", info.VolumeID, info.Name, info.Token != "", info.Domain)
	}

	// A Volume can be rebuilt locally from persisted id/name/token/domain
	// without a control plane call; only the handle is shown.
	local := sandbox.NewVolume(vol.VolumeID, vol.Name, vol.Token, vol.Domain, sandbox.NewConnectionConfig(configOpts...))
	fmt.Printf("Locally built volume: id=%s, name=%s\n", local.VolumeID, local.Name)

	// A second volume, mounted next to the first one, shows that each mount
	// is isolated to its own volume.
	fmt.Printf("\n--- Creating second volume: %s-b ---\n", volumeName)
	volB, err = volApi.Create(ctx, volumeName+"-b", createOpts...)
	if err != nil {
		return fmt.Errorf("failed to create second volume: %w", err)
	}
	fmt.Printf("Created volume: id=%s, name=%s\n", volB.VolumeID, volB.Name)

	// ========== 3. Mount the volume into a sandbox ==========
	fmt.Println("\n--- Mounting the volume into a sandbox ---")
	sb, err := createSandboxWithVolume(ctx, template, vol, volB, configOpts)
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
		sb, err = createSandboxWithVolume(ctx, picked, vol, volB, configOpts)
		if err != nil {
			printCreateSandboxError(err)
			return err
		}
		template = picked
	}
	fmt.Printf("Created sandbox: %s (template %s, volumes mounted at %s and %s)\n", sb.SandboxID(), template, mountPath, mountPathB)
	if !keep {
		defer func() {
			killed, killErr := sb.Kill(ctx)
			fmt.Printf("Sandbox %s killed: %v (err: %v)\n", sb.SandboxID(), killed, killErr)
			if killErr != nil {
				err = errors.Join(err, fmt.Errorf("cleanup: killing sandbox %s: %w", sb.SandboxID(), killErr))
			}
		}()
	}

	// Both mount points must be the requested volume mounts, not plain
	// writable directories: the isolation check below would pass on those as
	// well. Premise of this check: the example targets the Agents deployment
	// layout in which the CSI driver exposes every mount as a symlink under
	// /run/csi/mount-root/, so a mount with another shared root is rejected
	// as well. The symlink and its target are asserted, which tells a mount of
	// this layout from a plain directory; it does not prove the target is
	// currently mounted, and the target ends in md5(mount path), which is
	// stable per path and says nothing about which volume is behind it. The
	// two-way marker check below therefore verifies the file isolation between
	// the two paths, not the identity of the volumes. The files are written
	// from inside the sandbox: the Agents server does not serve the volume
	// content API (/volumecontent), so the SDK offers no content methods.
	fmt.Println("\n[0] Checking the mounts inside the sandbox")
	if code, _, err := runInSandbox(ctx, sb, fmt.Sprintf("ls -la /mnt/ ; ls -la %s/ %s/", mountPath, mountPathB)); err != nil || code != 0 {
		return fmt.Errorf("listing the mount points: exit=%d err=%v", code, err)
	}

	fmt.Println("\n[0a] Checking that both mount points are CSI mounts")
	for _, m := range []string{mountPath, mountPathB} {
		if code, out, err := runInSandbox(ctx, sb, fmt.Sprintf("readlink %s", m)); err != nil {
			return fmt.Errorf("readlink %s failed: %w", m, err)
		} else if code != 0 {
			// readlink exits 1 on a path that is not a symlink; anything else
			// (the command missing, a permission problem) shows the same way.
			return fmt.Errorf("readlink %s exited with %d: not a symlink (a plain directory?), or readlink itself failed", m, code)
		} else if !strings.HasPrefix(strings.TrimSpace(out), csiMountRoot) {
			return fmt.Errorf("%s points to %q, want a path under %s", m, strings.TrimSpace(out), csiMountRoot)
		} else {
			fmt.Printf("    %s -> %s\n", m, strings.TrimSpace(out))
		}
	}

	// Each mount must be its own volume. A failed cat proves nothing (the
	// mount could be broken), so each mount first has to write and read back
	// its own marker; then a successful directory listing of each mount must
	// not contain the other mount's marker.
	fmt.Println("\n[0b] Checking that the two volumes are isolated")
	for _, m := range []struct{ path, marker string }{{mountPath, "marker.txt"}, {mountPathB, "marker-b.txt"}} {
		if code, _, err := runInSandbox(ctx, sb, fmt.Sprintf("echo isolated > %s/%s", m.path, m.marker)); err != nil || code != 0 {
			return fmt.Errorf("writing %s/%s: exit=%d err=%v", m.path, m.marker, code, err)
		}
		if code, out, err := runInSandbox(ctx, sb, fmt.Sprintf("cat %s/%s", m.path, m.marker)); err != nil || code != 0 {
			return fmt.Errorf("reading back %s/%s: exit=%d err=%v", m.path, m.marker, code, err)
		} else if strings.TrimSpace(out) != "isolated" {
			return fmt.Errorf("%s/%s reads back %q, want %q", m.path, m.marker, strings.TrimSpace(out), "isolated")
		}
	}
	for _, m := range []struct{ path, foreign string }{{mountPath, "marker-b.txt"}, {mountPathB, "marker.txt"}} {
		fmt.Printf("    Listing %s (must not contain %s)\n", m.path, m.foreign)
		if code, out, err := runInSandbox(ctx, sb, fmt.Sprintf("ls -A %s/", m.path)); err != nil || code != 0 {
			return fmt.Errorf("listing %s: exit=%d err=%v", m.path, code, err)
		} else if strings.Contains(out, m.foreign) {
			return fmt.Errorf("volumes are not isolated: %s is listed under %s (%q)", m.foreign, m.path, strings.TrimSpace(out))
		}
	}

	// ========== 4. Reconnect by ID ==========
	fmt.Println("\n--- Reconnecting to the volume by ID ---")
	// Connect resolves the volume on the control plane (GET /volumes/{id}).
	reconnected, err := volApi.Connect(ctx, vol.VolumeID)
	if err != nil {
		return fmt.Errorf("reconnecting to %s: %w", vol.VolumeID, err)
	}
	if reconnected.VolumeID != vol.VolumeID || reconnected.Name != vol.Name {
		return fmt.Errorf("reconnected to id=%s name=%s, want id=%s name=%s", reconnected.VolumeID, reconnected.Name, vol.VolumeID, vol.Name)
	}
	fmt.Printf("Reconnected: id=%s, name=%s\n", reconnected.VolumeID, reconnected.Name)

	fmt.Println("\n========== Example completed ==========")
	return nil
}

// listVolumes prints all volumes of the team.
func listVolumes(ctx context.Context, volApi *sandbox.VolumeApi) error {
	volumes, err := volApi.List(ctx)
	if err != nil {
		return fmt.Errorf("listing volumes: %w", err)
	}
	fmt.Printf("Total volumes: %d\n", len(volumes))
	for _, v := range volumes {
		fmt.Printf("  - ID: %s, Name: %s\n", v.VolumeID, v.Name)
	}
	return nil
}

// demonstrateControlPlaneErrors exercises the typed errors of the control
// plane and fails when the server's answer does not map to the expected type.
func demonstrateControlPlaneErrors(ctx context.Context, volApi *sandbox.VolumeApi, configOpts []sandbox.ConnectionConfigOption, checkAuth bool) error {
	// 1. 401 -> *AuthenticationError, only when asked for: a cluster with API
	// key authentication disabled handles an invalid key as an anonymous user.
	if checkAuth {
		badKeyOpts := append([]sandbox.ConnectionConfigOption{}, configOpts...)
		badKeyOpts = append(badKeyOpts, sandbox.WithAPIKey("invalid-api-key"))
		if _, err := sandbox.NewVolumeApi(sandbox.NewConnectionConfig(badKeyOpts...)).List(ctx); err != nil {
			var authErr *sandbox.AuthenticationError
			if !errors.As(err, &authErr) {
				return fmt.Errorf("an invalid API key: got %T %v, want *AuthenticationError", err, err)
			}
			fmt.Printf("    401 -> AuthenticationError: %s\n", authErr.Message)
		} else {
			return errors.New("an invalid API key was accepted by the server")
		}
	} else {
		fmt.Println("    401 check skipped (pass -check-auth on a cluster with API key authentication enabled)")
	}

	// 2. 404 -> *VolumeNotFoundError, also matched by AsVolumeError.
	if _, err := volApi.GetInfo(ctx, "vol_does_not_exist"); err != nil {
		var notFound *sandbox.VolumeNotFoundError
		if !errors.As(err, &notFound) {
			return fmt.Errorf("GetInfo of a missing volume: got %T %v, want *VolumeNotFoundError", err, err)
		}
		fmt.Printf("    404 -> VolumeNotFoundError: %s\n", notFound.Message)
		volErr, ok := sandbox.AsVolumeError(err)
		if !ok {
			return fmt.Errorf("AsVolumeError does not match %T", err)
		}
		fmt.Printf("    AsVolumeError: status=%d message=%q\n", volErr.StatusCode, volErr.Message)
	}
	// Destroy of a missing volume returns false instead of an error.
	destroyed, err := volApi.Destroy(ctx, "vol_does_not_exist")
	if err != nil {
		return fmt.Errorf("Destroy of a missing volume: %w", err)
	}
	if destroyed {
		return errors.New("Destroy of a missing volume returned true, want false")
	}
	fmt.Printf("    Destroy of a missing volume returned: %v\n", destroyed)
	return nil
}

// createSandboxWithVolume creates a sandbox from template with the two
// volumes mounted at mountPath and mountPathB.
func createSandboxWithVolume(ctx context.Context, template string, vol, volB *sandbox.Volume, configOpts []sandbox.ConnectionConfigOption) (*sandbox.Sandbox, error) {
	return sandbox.Create(ctx, template,
		sandbox.WithConfig(configOpts...),
		sandbox.WithTimeout(300),
		sandbox.WithVolumeMounts([]api.SandboxVolumeMount{
			{Name: vol.Name, Path: mountPath},
			{Name: volB.Name, Path: mountPathB},
		}),
	)
}

// printCreateSandboxError prints the error and the server's response body:
// the generated client reports only the status, the reason is in the body.
func printCreateSandboxError(err error) {
	fmt.Printf("Failed to create sandbox with the volume mounted: %v\n", err)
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
