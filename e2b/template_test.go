package e2b

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestTemplateApiList(t *testing.T) {
	config, requests := newManagementTestConfig(t, func(w http.ResponseWriter, r *http.Request) {
		// Kruise Agents reports "deleting" for a template being deleted, which
		// is outside the build status enum of the generated API models.
		writeJSON(w, http.StatusOK, `[
			{
				"templateID": "tpl-1",
				"buildID": "build-1",
				"names": ["tpl-1"],
				"public": true,
				"buildStatus": "deleting",
				"cpuCount": 2,
				"memoryMB": 512,
				"diskSizeMB": 1024,
				"envdVersion": "0.1.1",
				"buildCount": 3,
				"spawnCount": 7,
				"createdAt": "2026-01-02T03:04:05Z",
				"updatedAt": "2026-01-03T04:05:06Z",
				"lastSpawnedAt": "2026-01-04T05:06:07Z"
			},
			{
				"templateID": "tpl-2",
				"buildStatus": "ready",
				"aliases": ["alias"]
			}
		]`)
	})

	templates, err := NewTemplateApi(config).List(context.Background())
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}
	if got, want := len(templates), 2; got != want {
		t.Fatalf("len(templates) = %d, want %d", got, want)
	}

	first := templates[0]
	if got, want := first.TemplateID, "tpl-1"; got != want {
		t.Errorf("TemplateID = %q, want %q", got, want)
	}
	if got, want := first.BuildID, "build-1"; got != want {
		t.Errorf("BuildID = %q, want %q", got, want)
	}
	if got, want := first.BuildStatus, "deleting"; got != want {
		t.Errorf("BuildStatus = %q, want %q", got, want)
	}
	if got, want := first.Names, []string{"tpl-1"}; len(got) != 1 || got[0] != want[0] {
		t.Errorf("Names = %v, want %v", got, want)
	}
	if !first.Public {
		t.Errorf("Public = false, want true")
	}
	if got, want := first.CpuCount, int32(2); got != want {
		t.Errorf("CpuCount = %d, want %d", got, want)
	}
	if got, want := first.MemoryMB, int32(512); got != want {
		t.Errorf("MemoryMB = %d, want %d", got, want)
	}
	if got, want := first.DiskSizeMB, int32(1024); got != want {
		t.Errorf("DiskSizeMB = %d, want %d", got, want)
	}
	if got, want := first.EnvdVersion, "0.1.1"; got != want {
		t.Errorf("EnvdVersion = %q, want %q", got, want)
	}
	if got, want := first.BuildCount, int32(3); got != want {
		t.Errorf("BuildCount = %d, want %d", got, want)
	}
	if got, want := first.SpawnCount, int64(7); got != want {
		t.Errorf("SpawnCount = %d, want %d", got, want)
	}
	if got, want := first.CreatedAt, time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC); !got.Equal(want) {
		t.Errorf("CreatedAt = %v, want %v", got, want)
	}
	if got, want := first.UpdatedAt, time.Date(2026, 1, 3, 4, 5, 6, 0, time.UTC); !got.Equal(want) {
		t.Errorf("UpdatedAt = %v, want %v", got, want)
	}
	if first.LastSpawnedAt == nil || !first.LastSpawnedAt.Equal(time.Date(2026, 1, 4, 5, 6, 7, 0, time.UTC)) {
		t.Errorf("LastSpawnedAt = %v, want 2026-01-04T05:06:07Z", first.LastSpawnedAt)
	}

	second := templates[1]
	if got, want := second.BuildStatus, "ready"; got != want {
		t.Errorf("BuildStatus = %q, want %q", got, want)
	}
	if second.LastSpawnedAt != nil {
		t.Errorf("LastSpawnedAt = %v, want nil", second.LastSpawnedAt)
	}

	recorded := nextManagementRequest(t, requests)
	if recorded.Method != http.MethodGet || recorded.Path != "/templates" {
		t.Errorf("request = %s %s, want GET /templates", recorded.Method, recorded.Path)
	}
	if got := recorded.Header.Get("X-API-Key"); got != "test-api-key" {
		t.Errorf("X-API-Key = %q, want test-api-key", got)
	}
}

func TestTemplateApiListEmpty(t *testing.T) {
	config, _ := newManagementTestConfig(t, func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, `[]`)
	})

	templates, err := NewTemplateApi(config).List(context.Background())
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}
	if templates == nil || len(templates) != 0 {
		t.Errorf("List() = %v, want an empty list", templates)
	}
}

func TestTemplateApiGetInfo(t *testing.T) {
	config, requests := newManagementTestConfig(t, func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, `{
			"templateID": "tpl-1",
			"public": true,
			"names": ["tpl-1"],
			"createdAt": "2026-01-02T03:04:05Z",
			"updatedAt": "2026-01-03T04:05:06Z",
			"spawnCount": 7,
			"builds": [
				{
					"buildID": "build-1",
					"status": "ready",
					"createdAt": "2026-01-02T03:04:05Z",
					"updatedAt": "2026-01-02T03:05:06Z",
					"finishedAt": "2026-01-02T03:05:06Z",
					"cpuCount": 2,
					"memoryMB": 512,
					"diskSizeMB": 1024,
					"envdVersion": "0.1.1"
				},
				{
					"buildID": "build-2",
					"status": "error",
					"createdAt": "2026-01-01T03:04:05Z",
					"updatedAt": "2026-01-01T03:05:06Z",
					"cpuCount": 1,
					"memoryMB": 256
				}
			]
		}`)
	})

	template, err := NewTemplateApi(config).GetInfo(context.Background(), "tpl-1")
	if err != nil {
		t.Fatalf("GetInfo() error = %v", err)
	}
	if got, want := template.TemplateID, "tpl-1"; got != want {
		t.Errorf("TemplateID = %q, want %q", got, want)
	}
	if !template.Public {
		t.Errorf("Public = false, want true")
	}
	if got, want := template.SpawnCount, int64(7); got != want {
		t.Errorf("SpawnCount = %d, want %d", got, want)
	}
	if got, want := len(template.Builds), 2; got != want {
		t.Fatalf("len(Builds) = %d, want %d", got, want)
	}

	build := template.Builds[0]
	if got, want := build.BuildID, "build-1"; got != want {
		t.Errorf("Builds[0].BuildID = %q, want %q", got, want)
	}
	if got, want := build.Status, "ready"; got != want {
		t.Errorf("Builds[0].Status = %q, want %q", got, want)
	}
	if build.FinishedAt == nil || !build.FinishedAt.Equal(time.Date(2026, 1, 2, 3, 5, 6, 0, time.UTC)) {
		t.Errorf("Builds[0].FinishedAt = %v, want 2026-01-02T03:05:06Z", build.FinishedAt)
	}
	if got, want := build.CpuCount, int32(2); got != want {
		t.Errorf("Builds[0].CpuCount = %d, want %d", got, want)
	}
	if got, want := build.MemoryMB, int32(512); got != want {
		t.Errorf("Builds[0].MemoryMB = %d, want %d", got, want)
	}
	if build.DiskSizeMB == nil || *build.DiskSizeMB != 1024 {
		t.Errorf("Builds[0].DiskSizeMB = %v, want 1024", build.DiskSizeMB)
	}
	if got, want := build.EnvdVersion, "0.1.1"; got != want {
		t.Errorf("Builds[0].EnvdVersion = %q, want %q", got, want)
	}

	// Optional fields stay empty when the server omits them.
	failed := template.Builds[1]
	if failed.FinishedAt != nil {
		t.Errorf("Builds[1].FinishedAt = %v, want nil", failed.FinishedAt)
	}
	if failed.DiskSizeMB != nil {
		t.Errorf("Builds[1].DiskSizeMB = %v, want nil", failed.DiskSizeMB)
	}

	if got, want := nextManagementRequest(t, requests).Path, "/templates/tpl-1"; got != want {
		t.Errorf("request path = %q, want %q", got, want)
	}
}

func TestTemplateApiGetInfoNotFound(t *testing.T) {
	config, _ := newManagementTestConfig(t, func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusNotFound, `{"message":"Template not found: missing"}`)
	})

	_, err := NewTemplateApi(config).GetInfo(context.Background(), "missing")
	if err == nil || !strings.Contains(err.Error(), "template missing not found") {
		t.Errorf("GetInfo() error = %v, want template missing not found", err)
	}
}

func TestTemplateApiGetInfoServerError(t *testing.T) {
	config, _ := newManagementTestConfig(t, func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusInternalServerError, `{"message":"cache not available"}`)
	})

	// The message of the error body is surfaced instead of the bare status code.
	_, err := NewTemplateApi(config).GetInfo(context.Background(), "tpl-1")
	if err == nil || !strings.Contains(err.Error(), "status 500: cache not available") {
		t.Errorf("GetInfo() error = %v, want status 500: cache not available", err)
	}
}

func TestTemplateApiDelete(t *testing.T) {
	for _, tc := range []struct {
		name        string
		status      int
		wantDeleted bool
		wantErr     bool
	}{
		{name: "deleted", status: http.StatusNoContent, wantDeleted: true},
		{name: "not found", status: http.StatusNotFound},
		{name: "server error", status: http.StatusInternalServerError, wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			config, requests := newManagementTestConfig(t, func(w http.ResponseWriter, r *http.Request) {
				writeJSON(w, tc.status, ``)
			})

			deleted, err := NewTemplateApi(config).Delete(context.Background(), "tpl-1")
			if tc.wantErr {
				if err == nil || !strings.Contains(err.Error(), "failed to delete template") {
					t.Fatalf("Delete() error = %v, want failed to delete template", err)
				}
			} else if err != nil {
				t.Fatalf("Delete() error = %v", err)
			}
			if deleted != tc.wantDeleted {
				t.Errorf("Delete() = %v, want %v", deleted, tc.wantDeleted)
			}

			recorded := nextManagementRequest(t, requests)
			if recorded.Method != http.MethodDelete || recorded.Path != "/templates/tpl-1" {
				t.Errorf("request = %s %s, want DELETE /templates/tpl-1", recorded.Method, recorded.Path)
			}
			if got := recorded.Header.Get("X-API-Key"); got != "test-api-key" {
				t.Errorf("X-API-Key = %q, want test-api-key", got)
			}
		})
	}
}

func TestSandboxApiDeleteSnapshot(t *testing.T) {
	// A snapshot is deleted through the template deletion endpoint.
	config, requests := newManagementTestConfig(t, func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusNoContent, ``)
	})

	deleted, err := NewSandboxApi(config).DeleteSnapshot(context.Background(), "snap-1")
	if err != nil {
		t.Fatalf("DeleteSnapshot() error = %v", err)
	}
	if !deleted {
		t.Errorf("DeleteSnapshot() = false, want true")
	}
	if got, want := nextManagementRequest(t, requests).Path, "/templates/snap-1"; got != want {
		t.Errorf("request path = %q, want %q", got, want)
	}
}
