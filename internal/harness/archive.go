// Reversible cleanup for harness installs: replaced targets and unrelated
// files under harness-owned roots are moved into ~/.artel/harness/.archives.
package harness

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// ArchivesRoot returns the root directory holding pre-install archives.
func ArchivesRoot(home string) string {
	return filepath.Join(home, ".artel", "harness", ".archives")
}

// PayloadPath returns the stored copy of a home-relative target inside stateDir.
func PayloadPath(stateDir, target string) string {
	return filepath.Join(stateDir, "payload", filepath.FromSlash(target))
}

// ArchivePlan lists existing files that an install will move out of the way.
// Unrelated entries may be whole directories when no harness target lives
// underneath them.
type ArchivePlan struct {
	Dir       string
	Replaced  []string
	Unrelated []string
}

// HasChanges reports whether anything will be moved into the archive.
func (p *ArchivePlan) HasChanges() bool {
	return p != nil && (len(p.Replaced) > 0 || len(p.Unrelated) > 0)
}

// PlanArchive computes the archive destination and the replaced/unrelated
// entries for a set of planned changes. It does not touch the filesystem.
func PlanArchive(home, setupName string, changes []Change) *ArchivePlan {
	plan := &ArchivePlan{
		Dir: filepath.Join(ArchivesRoot(home), time.Now().Format("20060102-150405")+"-"+sanitizeKey(setupName)),
	}
	managed := map[string]bool{}
	for _, c := range changes {
		managed[strings.ToLower(c.Target)] = true
		if c.Action == "replace" {
			plan.Replaced = append(plan.Replaced, c.Target)
		}
	}
	sort.Strings(plan.Replaced)

	var roots []string
	seenRoot := map[string]bool{}
	for _, c := range changes {
		for _, root := range []string{".agents/profiles", ".agents/skills", ".agents/configs", ".kimi-code/hooks"} {
			if (c.Target == root || strings.HasPrefix(c.Target, root+"/")) && !seenRoot[root] {
				seenRoot[root] = true
				roots = append(roots, root)
			}
		}
	}
	sort.Strings(roots)

	for _, root := range roots {
		plan.Unrelated = append(plan.Unrelated, sweepRoot(home, root, managed)...)
	}
	sort.Strings(plan.Unrelated)
	return plan
}

func sweepRoot(home, root string, managed map[string]bool) []string {
	base := filepath.Join(home, filepath.FromSlash(root))
	if info, err := os.Lstat(base); err != nil || !info.IsDir() {
		return nil
	}
	var unrelated []string
	_ = filepath.WalkDir(base, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		rel, rerr := filepath.Rel(home, p)
		if rerr != nil || rel == root {
			return nil
		}
		relSlash := filepath.ToSlash(rel)
		lower := strings.ToLower(relSlash)
		if managed[lower] {
			return nil
		}
		if d.IsDir() {
			prefix := lower + "/"
			for m := range managed {
				if strings.HasPrefix(m, prefix) {
					return nil
				}
			}
			unrelated = append(unrelated, relSlash+"/")
			return filepath.SkipDir
		}
		unrelated = append(unrelated, relSlash)
		return nil
	})
	return unrelated
}

// ReportArchive prints replaced and unrelated entries and where they go.
func ReportArchive(plan *ArchivePlan) {
	if !plan.HasChanges() {
		return
	}
	fmt.Printf("Archive: %s\n", plan.Dir)
	for _, target := range plan.Replaced {
		fmt.Printf("archive replaced: %s\n", target)
	}
	for _, rel := range plan.Unrelated {
		fmt.Printf("archive unrelated (not in harness): %s\n", rel)
	}
}

// archiveExisting moves src into the archive at rel, preserving the old
// content even when src is a symlink into the harness payload directory.
func archiveExisting(archiveDir, src, rel string, stateDir string) error {
	if archiveDir == "" {
		return nil
	}
	if stateDir != "" && IsPayloadLink(src, stateDir) {
		data, err := os.ReadFile(src)
		if err != nil {
			return err
		}
		mode := os.FileMode(0o644)
		if info, err := os.Stat(src); err == nil {
			mode = info.Mode().Perm()
		}
		return writeAtomic(filepath.Join(archiveDir, filepath.FromSlash(rel)), data, mode)
	}
	return moveIntoArchive(archiveDir, src, rel)
}

func moveIntoArchive(archiveDir, src, rel string) error {
	dest := filepath.Join(archiveDir, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return err
	}
	if _, err := os.Lstat(src); err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	return os.Rename(src, dest)
}

// IsPayloadLink reports whether dest is a symlink into stateDir/payload.
func IsPayloadLink(dest, stateDir string) bool {
	info, err := os.Lstat(dest)
	if err != nil || info.Mode()&os.ModeSymlink == 0 {
		return false
	}
	link, err := os.Readlink(dest)
	if err != nil {
		return false
	}
	if !filepath.IsAbs(link) {
		link = filepath.Join(filepath.Dir(dest), link)
	}
	payloadRoot := filepath.Join(stateDir, "payload") + string(filepath.Separator)
	return strings.HasPrefix(filepath.Clean(link)+string(filepath.Separator), payloadRoot)
}
