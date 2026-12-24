package compose

import "testing"

func TestPreflightBlocks(t *testing.T) {
	in := PreflightInput{
		SourceArch: "amd64", TargetArch: "arm64",
		TargetFreeBytes: 1000, EstimatedBytes: 2000,
		TargetPortsInUse: []int{8096}, StackPorts: []int{8096, 9000},
		TargetStackExists: true, OverwriteAcked: false,
		SourceNodeID: "a", TargetNodeID: "b",
		HasSystemBind: true, HasExternalVolume: true, HasDevice: true,
		Disposition: DispositionRetain,
	}
	r := BuildPreflightReport(in)
	wantBlocks := map[string]bool{"arch-mismatch": true, "insufficient-disk": true, "port-conflict": true, "stack-exists": true}
	got := map[string]bool{}
	for _, b := range r.Blocks {
		got[b.Code] = true
	}
	for code := range wantBlocks {
		if !got[code] {
			t.Errorf("expected block %q, blocks=%+v", code, r.Blocks)
		}
	}
	wantWarn := map[string]bool{"system-bind": true, "external-volume": true, "device-required": true}
	gotW := map[string]bool{}
	for _, w := range r.Warnings {
		gotW[w.Code] = true
	}
	for code := range wantWarn {
		if !gotW[code] {
			t.Errorf("expected warning %q, warnings=%+v", code, r.Warnings)
		}
	}
}

func TestPreflightCleanPasses(t *testing.T) {
	in := PreflightInput{
		SourceArch: "amd64", TargetArch: "amd64",
		TargetFreeBytes: 10_000, EstimatedBytes: 1000,
		StackPorts: []int{8096}, TargetPortsInUse: []int{22},
		SourceNodeID: "a", TargetNodeID: "b", Disposition: DispositionRetain,
	}
	r := BuildPreflightReport(in)
	if len(r.Blocks) != 0 {
		t.Fatalf("expected no blocks, got %+v", r.Blocks)
	}
}

func TestPreflightSameNodeBlocks(t *testing.T) {
	r := BuildPreflightReport(PreflightInput{SourceNodeID: "a", TargetNodeID: "a", Disposition: DispositionRetain})
	found := false
	for _, b := range r.Blocks {
		if b.Code == "same-node" {
			found = true
		}
	}
	if !found {
		t.Fatal("source==target must block")
	}
}

func TestPreflightDataWarnings(t *testing.T) {
	r := BuildPreflightReport(PreflightInput{
		SourceNodeID: "a", TargetNodeID: "b",
		SourceArch: "amd64", TargetArch: "amd64",
		HasAbsBind:     true,
		EstimatedBytes: 8 << 30, // > 5 GiB → large-transfer
	})
	if len(r.Blocks) != 0 {
		t.Fatalf("unexpected blocks: %+v", r.Blocks)
	}
	want := map[string]bool{"absolute-bind-write": false, "large-transfer": false}
	for _, w := range r.Warnings {
		if _, ok := want[w.Code]; ok {
			want[w.Code] = true
		}
	}
	for code, seen := range want {
		if !seen {
			t.Errorf("expected warning %q, warnings=%+v", code, r.Warnings)
		}
	}
}

func hasBlock(r PreflightReport, code string) bool {
	for _, b := range r.Blocks {
		if b.Code == code {
			return true
		}
	}
	return false
}

func TestPreflightSplitFilesystemDiskCheck(t *testing.T) {
	base := PreflightInput{
		SourceNodeID: "a", TargetNodeID: "b",
		SourceArch: "amd64", TargetArch: "amd64", Disposition: DispositionRetain,
	}

	// Separate devices: docker FS too small for volumes/images → docker block,
	// stacks FS has room → no stacks block.
	sep := base
	sep.TargetSameDevice = false
	sep.EstimatedBytes, sep.TargetFreeBytes = 100, 1_000_000
	sep.EstimatedDockerBytes, sep.TargetDockerFreeBytes = 5_000, 1_000
	r := BuildPreflightReport(sep)
	if !hasBlock(r, "insufficient-disk-docker") || hasBlock(r, "insufficient-disk") {
		t.Fatalf("want docker-only disk block, got %+v", r.Blocks)
	}

	// Same device: the COMBINED total must fit a single free figure.
	same := base
	same.TargetSameDevice = true
	same.EstimatedBytes, same.EstimatedDockerBytes, same.TargetFreeBytes = 600, 600, 1_000 // 1200 > 1000
	if r2 := BuildPreflightReport(same); !hasBlock(r2, "insufficient-disk") {
		t.Fatalf("same-device combined total should block, got %+v", r2.Blocks)
	}

	// Separate devices, each portion fits its own FS → no block even though the
	// SUM exceeds either single free (the old single-FS check would over-block).
	fits := base
	fits.TargetSameDevice = false
	fits.EstimatedBytes, fits.TargetFreeBytes = 600, 1_000
	fits.EstimatedDockerBytes, fits.TargetDockerFreeBytes = 600, 1_000
	if r3 := BuildPreflightReport(fits); hasBlock(r3, "insufficient-disk") || hasBlock(r3, "insufficient-disk-docker") {
		t.Fatalf("each portion fits its own FS; should not block: %+v", r3.Blocks)
	}
}

// A database on an anonymous volume was neither copied nor mentioned; with
// "Delete" its only copy went with the source.
func TestPreflightNamesWhatIsNotCopied(t *testing.T) {
	r := BuildPreflightReport(PreflightInput{
		SourceNodeID: "a", TargetNodeID: "b",
		UnnamedVolumes: []string{"db: /var/lib/postgresql/data"},
		LeftFiles:      []string{"Dockerfile"},
	})
	codes := map[string]string{}
	for _, w := range r.Warnings {
		codes[w.Code] = w.Detail
	}
	if codes["unnamed-volume"] != "db: /var/lib/postgresql/data" || codes["left-files"] != "Dockerfile" {
		t.Errorf("warnings = %+v", r.Warnings)
	}
	for d, blocked := range map[Disposition]bool{DispositionRetain: false, DispositionClone: false, DispositionDelete: true} {
		got := r
		got.Blocks = nil
		refuseLosing(&got, d)
		if (len(got.Blocks) > 0) != blocked {
			t.Errorf("%s: blocks = %+v, want blocked = %v", d, got.Blocks, blocked)
		}
	}
}

func TestParseStackConfigKeepsVolumesWithoutAName(t *testing.T) {
	facts, err := parseStackConfig([]byte(`{"services":{"db":{"image":"postgres","volumes":[{"type":"volume","target":"/data"},{"type":"volume","source":"named","target":"/x"}]}},"volumes":{"named":{"name":"app_named"}}}`), "/opt/stacks/app")
	if err != nil {
		t.Fatal(err)
	}
	if len(facts.UnnamedVolumes) != 1 || facts.UnnamedVolumes[0] != "db: /data" || len(facts.Volumes) != 1 {
		t.Errorf("unnamed %v, named %v", facts.UnnamedVolumes, facts.Volumes)
	}
}
