package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"strings"
	"time"

	api "github.com/openkruise/agents-api/e2b/api"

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
	flag.Parse()

	if err := run(context.Background(), *keep); err != nil {
		log.Fatal(err)
	}
}

// run executes the example and returns the first fatal error, so the deferred
// cleanup in this function runs before main exits; log.Fatal inside would skip
// it and leak the volumes.
func run(ctx context.Context, keep bool) error {
	apiKey := envOr("E2B_API_KEY", defaultAPIKey)
	domain := envOr("E2B_DOMAIN", defaultDomain)
	// E2B_TEMPLATE is optional: when unset, a template is picked from the
	// cluster below instead of trying the official default name, which the
	// cluster may not have.
	template := os.Getenv("E2B_TEMPLATE")
	volumeName := fmt.Sprintf("go-sdk-example-%d", time.Now().UnixNano())

	fmt.Println("========== E2B Volume Go SDK Example ==========")
	fmt.Printf("Config: domain=%s, template=%s\n", domain, envOr("E2B_TEMPLATE", "(auto)"))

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
	listVolumes(ctx, volApi)

	// Error mapping on the control plane: a wrong API key is an
	// *AuthenticationError (HTTP 401), a missing volume a *VolumeNotFoundError.
	fmt.Println("\n--- Control plane error mapping ---")
	demonstrateControlPlaneErrors(ctx, volApi, configOpts)

	fmt.Printf("\n--- Creating volume: %s ---\n", volumeName)
	vol, err := volApi.Create(ctx, volumeName, nil)
	if err != nil {
		return fmt.Errorf("failed to create volume: %w", err)
	}
	fmt.Printf("Created volume: id=%s, name=%s, domain=%q\n", vol.VolumeID, vol.Name, vol.Domain)

	// VolumeApi.GetInfo returns the VolumeAndToken (id + name + token + domain)
	// that VolumeApi.Connect resolves through the same GET /volumes/{id} call.
	if info, err := volApi.GetInfo(ctx, vol.VolumeID); err != nil {
		fmt.Printf("Error getting volume info: %v\n", err)
	} else {
		// The token is a credential: print only whether it is present.
		fmt.Printf("GetInfo: id=%s, name=%s, token-present=%t, domain=%q\n", info.VolumeID, info.Name, info.Token != "", info.Domain)
	}

	// A Volume can be rebuilt locally from persisted id/name/token/domain
	// without a control plane call. Its content methods are unsupported on
	// this server (ErrVolumeContentUnsupported), so only the handle is shown.
	local := sandbox.NewVolume(vol.VolumeID, vol.Name, vol.Token, vol.Domain, sandbox.NewConnectionConfig(configOpts...))
	fmt.Printf("Locally built volume: id=%s, name=%s\n", local.VolumeID, local.Name)

	// Register the cleanup before anything else can fail, so the first
	// volume is destroyed even when the second Create fails.
	var volB *sandbox.Volume
	if !keep {
		defer func() {
			fmt.Println("\n--- Cleaning up ---")
			for _, v := range []*sandbox.Volume{vol, volB} {
				if v == nil {
					continue
				}
				destroyed, err := volApi.Destroy(ctx, v.VolumeID)
				fmt.Printf("Volume %s destroyed: %v (err: %v)\n", v.VolumeID, destroyed, err)
			}
		}()
	}

	// A second volume, mounted next to the first one, shows that each mount
	// is isolated to its own volume.
	fmt.Printf("\n--- Creating second volume: %s-b ---\n", volumeName)
	volB, err = volApi.Create(ctx, volumeName+"-b", nil)
	if err != nil {
		return fmt.Errorf("failed to create second volume: %w", err)
	}
	fmt.Printf("Created volume: id=%s, name=%s\n", volB.VolumeID, volB.Name)

	// ========== 3. Volume content operations (no sandbox needed) ==========
	fmt.Println("\n--- Volume Content Operations ---")
	contentOK := demonstrateContentOperations(ctx, vol)
	if !contentOK {
		// The control plane and the mount below still work without it.
		fmt.Println("\nWarning: the volume content API is not available on this platform;")
		fmt.Println("skipping the content checks inside the sandbox. Control plane and mount continue.")
	}

	// ========== 4. Mount the volume into a sandbox ==========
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
			killed, err := sb.Kill(ctx)
			fmt.Printf("Sandbox %s killed: %v (err: %v)\n", sb.SandboxID(), killed, err)
		}()
	}

	// The mounts themselves are visible even when the volume content API is
	// absent. Each mount point is a symlink into the CSI mount root whose
	// target ends in md5(mount path): it is stable per path across runs and
	// says nothing about which volume is mounted, so the isolation check
	// below is what tells the mounts apart.
	fmt.Println("\n[0] Checking the mounts inside the sandbox")
	runInSandbox(ctx, sb, fmt.Sprintf("ls -la /mnt/ ; ls -la %s/ %s-b/", mountPath, mountPath))

	// Each mount must be its own volume: a file written through mount A must
	// not be visible through mount B (the cat is expected to fail).
	fmt.Println("\n[0b] Checking that the two volumes are isolated (cat is expected to fail)")
	runInSandbox(ctx, sb, fmt.Sprintf("echo marker > %s/marker.txt && ls -la %s/", mountPath, mountPath))
	runInSandbox(ctx, sb, fmt.Sprintf("cat %s-b/marker.txt", mountPath))

	// The content checks need the volume content API, which the Agents server
	// does not serve yet; the mounts alone are checked without it.
	if contentOK {
		// The file written through the volume API must be visible inside the sandbox.
		fmt.Println("\n[1] Reading the volume file from inside the sandbox")
		runInSandbox(ctx, sb, fmt.Sprintf("cat %s/data/hello.txt", mountPath))

		// And a file written inside the sandbox must be readable through the volume API.
		fmt.Println("\n[2] Writing a file inside the sandbox and reading it through the volume API")
		runInSandbox(ctx, sb, fmt.Sprintf("echo from-sandbox > %s/from-sandbox.txt", mountPath))
		if data, err := vol.ReadFile(ctx, "from-sandbox.txt"); err != nil {
			fmt.Printf("    Error reading through the volume API: %v\n", err)
		} else {
			fmt.Printf("    Read through the volume API: %q\n", strings.TrimSpace(string(data)))
		}
	}

	// ========== 5. Reconnect by ID ==========
	fmt.Println("\n--- Reconnecting to the volume by ID ---")
	// Connect resolves the volume on the control plane (GET /volumes/{id});
	// the content check needs the content API.
	reconnected, err := volApi.Connect(ctx, vol.VolumeID)
	if err != nil {
		fmt.Printf("Error reconnecting: %v\n", err)
	} else if !contentOK {
		fmt.Printf("Reconnected: id=%s, name=%s (content API unavailable, skipping the file check)\n", reconnected.VolumeID, reconnected.Name)
	} else {
		info, err := reconnected.GetInfo(ctx, "data/hello.txt")
		if err != nil {
			fmt.Printf("Error after reconnect: %v\n", err)
		} else {
			fmt.Printf("Reconnected: id=%s, name=%s, data/hello.txt size=%d\n", reconnected.VolumeID, reconnected.Name, info.Size)
		}
	}

	fmt.Println("\n========== Example completed ==========")
	return nil
}

// listVolumes prints all volumes of the team.
func listVolumes(ctx context.Context, volApi *sandbox.VolumeApi) {
	volumes, err := volApi.List(ctx)
	if err != nil {
		fmt.Printf("Error listing volumes: %v\n", err)
		return
	}
	fmt.Printf("Total volumes: %d\n", len(volumes))
	for _, v := range volumes {
		fmt.Printf("  - ID: %s, Name: %s\n", v.VolumeID, v.Name)
	}
}

// demonstrateControlPlaneErrors shows the typed errors of the control plane.
func demonstrateControlPlaneErrors(ctx context.Context, volApi *sandbox.VolumeApi, configOpts []sandbox.ConnectionConfigOption) {
	// 1. 401 -> *AuthenticationError.
	badKeyOpts := append([]sandbox.ConnectionConfigOption{}, configOpts...)
	badKeyOpts = append(badKeyOpts, sandbox.WithAPIKey("invalid-api-key"))
	if _, err := sandbox.NewVolumeApi(sandbox.NewConnectionConfig(badKeyOpts...)).List(ctx); err != nil {
		var authErr *sandbox.AuthenticationError
		if errors.As(err, &authErr) {
			fmt.Printf("    401 -> AuthenticationError: %s\n", authErr.Message)
		} else {
			fmt.Printf("    401 not mapped to AuthenticationError, got: %T %v\n", err, err)
		}
	} else {
		fmt.Println("    Warning: an invalid API key was accepted")
	}

	// 2. 404 -> *VolumeNotFoundError, also matched by AsVolumeError.
	if _, err := volApi.GetInfo(ctx, "vol_does_not_exist"); err != nil {
		var notFound *sandbox.VolumeNotFoundError
		if errors.As(err, &notFound) {
			fmt.Printf("    404 -> VolumeNotFoundError: %s\n", notFound.Message)
		} else {
			fmt.Printf("    404 not mapped to VolumeNotFoundError, got: %T %v\n", err, err)
		}
		if volErr, ok := sandbox.AsVolumeError(err); ok {
			fmt.Printf("    AsVolumeError: status=%d message=%q\n", volErr.StatusCode, volErr.Message)
		}
	}
	// Destroy of a missing volume returns false instead of an error.
	if destroyed, err := volApi.Destroy(ctx, "vol_does_not_exist"); err != nil {
		fmt.Printf("    Destroy of a missing volume errored: %v\n", err)
	} else {
		fmt.Printf("    Destroy of a missing volume returned: %v\n", destroyed)
	}
}

// demonstrateContentOperations exercises the Volume content API surface. It
// reports whether the volume API accepted the writes, so the caller can tell
// an unavailable content API from a failing one. The Agents server does not
// serve the content API yet, so every call currently returns
// sandbox.ErrVolumeContentUnsupported and the function reports false.
func demonstrateContentOperations(ctx context.Context, vol *sandbox.Volume) bool {
	// 1. Create a directory without options (parents must exist).
	fmt.Println("\n[1] Creating directory: plain")
	if _, err := vol.MakeDir(ctx, "plain", nil); err != nil {
		fmt.Printf("    Error: %v\n", err)
	}
	// Force creates missing parents.
	fmt.Println("    Creating directory with Force: data/nested")
	if _, err := vol.MakeDir(ctx, "data/nested", &sandbox.VolumeWriteOpts{Force: boolPtr(true)}); err != nil {
		fmt.Printf("    Error: %v\n", err)
		return false
	}

	// 2. Write a file, then overwrite it with Force and explicit uid/gid/mode.
	fmt.Println("\n[2] Writing file: data/hello.txt")
	if _, err := vol.WriteFile(ctx, "data/hello.txt", []byte("Hello from the volume API!\n"), nil); err != nil {
		fmt.Printf("    Error: %v\n", err)
		return false
	}

	// 3. Write a file without overwriting: a second write without Force is
	// rejected by the server, Force overwrites.
	fmt.Println("\n[3] Writing again without Force (expected to be rejected when the file exists)")
	if _, err := vol.WriteFile(ctx, "data/hello.txt", []byte("overwritten\n"), nil); err != nil {
		fmt.Printf("    Rejected as expected: %v\n", err)
	} else {
		fmt.Println("    Overwritten (server allows overwrite without Force)")
	}
	fmt.Println("    Overwriting with Force, uid=1000, gid=1000, mode=0640")
	if stat, err := vol.WriteFile(ctx, "data/hello.txt", []byte("overwritten with Force\n"), &sandbox.VolumeWriteOpts{
		VolumeMetadataOpts: sandbox.VolumeMetadataOpts{UID: uint32Ptr(1000), GID: uint32Ptr(1000), Mode: uint32Ptr(0640)},
		Force:              boolPtr(true),
	}); err != nil {
		fmt.Printf("    Error: %v\n", err)
	} else {
		fmt.Printf("    Written: uid=%d gid=%d mode=%o\n", stat.UID, stat.GID, stat.Mode)
	}

	// 4. Stream a file into the volume, with Force to overwrite.
	fmt.Println("\n[4] Streaming file: data/stream.txt")
	stream := io.MultiReader(strings.NewReader("chunk-1 "), bytes.NewReader([]byte("chunk-2")))
	if _, err := vol.WriteFileStream(ctx, "data/stream.txt", stream, &sandbox.VolumeWriteOpts{Force: boolPtr(true)}); err != nil {
		fmt.Printf("    Error: %v\n", err)
	}

	// 5. Get info / exists.
	fmt.Println("\n[5] Getting info and checking existence")
	if info, err := vol.GetInfo(ctx, "data/hello.txt"); err != nil {
		fmt.Printf("    Error: %v\n", err)
	} else {
		fmt.Printf("    Name: %s, Type: %s, Size: %d, Mode: %o, UID: %d, GID: %d, Mtime: %s, Target: %q\n",
			info.Name, info.Type, info.Size, info.Mode, info.UID, info.GID, info.Mtime, info.Target)
	}
	if exists, err := vol.Exists(ctx, "data/missing.txt"); err != nil {
		fmt.Printf("    Error: %v\n", err)
	} else {
		fmt.Printf("    data/missing.txt exists: %v\n", exists)
	}

	// 6. List a directory recursively.
	fmt.Println("\n[6] Listing data/ (depth 2)")
	entries, err := vol.List(ctx, "data", 2)
	if err != nil {
		fmt.Printf("    Error: %v\n", err)
	} else {
		for _, e := range entries {
			fmt.Printf("    - %s %s (size: %d)\n", e.Type, e.Path, e.Size)
		}
	}

	// 7. Read the file buffered and streamed.
	fmt.Println("\n[7] Reading data/hello.txt")
	if data, err := vol.ReadFile(ctx, "data/hello.txt"); err != nil {
		fmt.Printf("    Error: %v\n", err)
	} else {
		fmt.Printf("    ReadFile: %q\n", strings.TrimSpace(string(data)))
	}
	idle := 30 * time.Second
	if rc, err := vol.ReadFileStream(ctx, "data/stream.txt", &sandbox.VolumeReadOpts{StreamIdleTimeout: &idle}); err != nil {
		fmt.Printf("    Error: %v\n", err)
	} else {
		data, readErr := io.ReadAll(rc)
		rc.Close()
		if readErr != nil {
			fmt.Printf("    Read error: %v\n", readErr)
		} else {
			fmt.Printf("    ReadFileStream: %q\n", strings.TrimSpace(string(data)))
		}
	}
	// Without options the idle timeout defaults to the 1-hour file timeout.
	if rc, err := vol.ReadFileStream(ctx, "data/stream.txt", nil); err != nil {
		fmt.Printf("    Error: %v\n", err)
	} else {
		data, readErr := io.ReadAll(rc)
		rc.Close()
		if readErr != nil {
			fmt.Printf("    Read error: %v\n", readErr)
		} else {
			fmt.Printf("    ReadFileStream (no opts): %q\n", strings.TrimSpace(string(data)))
		}
	}

	// 8. Update metadata: mode first, then uid/gid (chown may be rejected by
	// the platform; mode is checked independently).
	fmt.Println("\n[8] Updating metadata of data/hello.txt")
	if _, err := vol.UpdateMetadata(ctx, "data/hello.txt", sandbox.VolumeMetadataOpts{Mode: uint32Ptr(0600)}); err != nil {
		fmt.Printf("    Error: %v\n", err)
	} else if info, err := vol.GetInfo(ctx, "data/hello.txt"); err == nil {
		fmt.Printf("    Mode after update: %o\n", info.Mode)
	}
	if stat, err := vol.UpdateMetadata(ctx, "data/hello.txt", sandbox.VolumeMetadataOpts{UID: uint32Ptr(1000), GID: uint32Ptr(1000)}); err != nil {
		fmt.Printf("    Error updating uid/gid: %v\n", err)
	} else {
		fmt.Printf("    uid/gid after update: %d/%d\n", stat.UID, stat.GID)
	}

	// 9. Typed errors: a missing path is a *VolumePathNotFoundError.
	fmt.Println("\n[9] Getting info of a missing path (expected *VolumePathNotFoundError)")
	if _, err := vol.GetInfo(ctx, "data/missing.txt"); err != nil {
		var pathErr *sandbox.VolumePathNotFoundError
		if errors.As(err, &pathErr) {
			fmt.Printf("    Got VolumePathNotFoundError: %s\n", pathErr.Message)
		} else {
			fmt.Printf("    Got other error: %v\n", err)
		}
	}

	// 10. Remove files and an empty directory.
	fmt.Println("\n[10] Removing data/stream.txt and plain")
	if err := vol.Remove(ctx, "data/stream.txt"); err != nil {
		fmt.Printf("    Error: %v\n", err)
	}
	if err := vol.Remove(ctx, "plain"); err != nil {
		fmt.Printf("    Error: %v\n", err)
	}
	return true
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

// runInSandbox runs a command inside the sandbox and prints its output.
func runInSandbox(ctx context.Context, sb *sandbox.Sandbox, cmd string) {
	res, err := sb.Commands.Run(ctx, cmd)
	if err != nil {
		fmt.Printf("    Error: %v\n", err)
		return
	}
	fmt.Printf("    Exit: %d, Stdout: %s", res.ExitCode, res.Stdout)
}

func boolPtr(b bool) *bool       { return &b }
func uint32Ptr(v uint32) *uint32 { return &v }
