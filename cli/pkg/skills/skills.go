// Copyright (c) 2026, Choreo Labs LLC. (https://choreolabs.com).
//
// Choreo Labs LLC licenses this file to you under the Apache License,
// Version 2.0 (the "License"); you may not use this file except
// in compliance with the License.
// You may obtain a copy of the License at
//
// http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing,
// software distributed under the License is distributed on an
// "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
// KIND, either express or implied.  See the License for the
// specific language governing permissions and limitations
// under the License.

package skills

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
)

// SkillMeta holds metadata parsed from SKILL.md frontmatter.
type SkillMeta struct {
	Name        string `json:"name"`
	Description string `json:"description"`
}

// InstalledSkill describes a skill on disk.
type InstalledSkill struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Path        string `json:"path"`
}

// LinkInfo describes a symlink created in a tool directory.
type LinkInfo struct {
	Skill    string `json:"skill"`
	LinkPath string `json:"link_path"`
}

// InstallResult holds the outcome of an Install operation.
// RemovedSkills names skills an earlier install put in destDir that the
// catalog no longer has; Install deletes them, and RemovedLinks their links.
type InstallResult struct {
	Skills        []InstalledSkill `json:"skills"`
	Links         []LinkInfo       `json:"links"`
	RemovedSkills []string         `json:"removed_skills,omitempty"`
	RemovedLinks  []string         `json:"removed_links,omitempty"`
}

// RemoveResult holds the outcome of a Remove operation.
// UnmanagedSkills names skill directories amctl has no install record for;
// they are reported but left on disk.
type RemoveResult struct {
	RemovedSkills   []string `json:"removed_skills"`
	RemovedLinks    []string `json:"removed_links"`
	UnmanagedSkills []string `json:"unmanaged_skills,omitempty"`
}

// SkillInfo describes a skill in the catalog and any on-disk presence.
// Path is omitted from JSON when the skill exists only on the remote.
type SkillInfo struct {
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Path        string   `json:"path,omitempty"`
	ActiveLinks []string `json:"active_links,omitempty"`
	NativeTools []string `json:"native_tools,omitempty"`
}

// DefaultDestRel is the relative path (from home) for the canonical skill directory.
const DefaultDestRel = ".agents/skills"

// manifestName is the file inside destDir recording which skills amctl
// installed. Remove deletes only what this manifest claims, so skills the
// user put in destDir themselves are never touched — destDir is frequently a
// symlink into a directory the user manages by other means.
const manifestName = ".amctl-skills.json"

// manifest is the on-disk shape of manifestName.
type manifest struct {
	Skills []string `json:"skills"`
}

// readManifest returns the skill names amctl recorded in destDir. Only an
// absent manifest means "amctl owns nothing"; a record that exists but cannot
// be read is an error, because silently treating it as empty would let Remove
// discard ownership it merely failed to load. Names are validated because
// Remove turns them straight into paths it deletes.
func readManifest(destDir string) ([]string, error) {
	data, err := os.ReadFile(filepath.Join(destDir, manifestName))
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read install record: %w", err)
	}
	var m manifest
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, fmt.Errorf("parse install record %s: %w", filepath.Join(destDir, manifestName), err)
	}
	var names []string
	for _, name := range m.Skills {
		if validSkillName(name) {
			names = append(names, name)
		}
	}
	return names, nil
}

// writeManifest records names as the set of skills amctl owns in destDir,
// deleting the manifest once nothing is left to own.
func writeManifest(destDir string, names []string) error {
	path := filepath.Join(destDir, manifestName)
	if len(names) == 0 {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	slices.Sort(names)
	data, err := json.MarshalIndent(manifest{Skills: names}, "", "  ")
	if err != nil {
		return err
	}
	// The manifest decides what Remove may delete, so commit it atomically: a
	// half-written file reads back as "amctl owns nothing".
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, append(data, '\n'), 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

// KnownNativeTools lists tools that read installed skills directly from
// DefaultDestRel and therefore do not need a per-tool symlink directory.
// Codex discovers skills from $HOME/.agents/skills natively
// (https://developers.openai.com/codex/skills.md).
var KnownNativeTools = []string{"codex"}

// validSkillName reports whether name is safe to use as a top-level skill
// directory: non-empty, not "." or "..", and contains no path separators.
func validSkillName(name string) bool {
	if name == "" || name == "." || name == ".." {
		return false
	}
	return !strings.ContainsAny(name, `/\`)
}

// validSkillRelPath reports whether rel is safe to use as a relative path
// inside a skill directory: non-empty, not absolute, no backslashes (which
// can act as separators on some platforms), and no ".." segments.
func validSkillRelPath(rel string) bool {
	if rel == "" || strings.HasPrefix(rel, "/") || strings.ContainsRune(rel, '\\') {
		return false
	}
	cleaned := path.Clean(rel)
	if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") {
		return false
	}
	return true
}

// knownToolDirs are the relative paths (from home) of tool skill directories.
var knownToolDirs = []string{
	filepath.Join(".claude", "skills"),
	filepath.Join(".cursor", "skills"),
	filepath.Join(".windsurf", "skills"),
}

// DetectToolDirs returns the subset of known tool skill directories that
// exist under homeDir.
func DetectToolDirs(homeDir string) []string {
	var dirs []string
	for _, rel := range knownToolDirs {
		abs := filepath.Join(homeDir, rel)
		info, err := os.Stat(abs)
		if err == nil && info.IsDir() {
			dirs = append(dirs, abs)
		}
	}
	return dirs
}

// ResolveLocations returns the canonical install destination and detected
// tool directories for the current user.
func ResolveLocations() (destDir string, toolDirs []string, err error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", nil, err
	}
	return filepath.Join(home, DefaultDestRel), DetectToolDirs(home), nil
}

// Install reads every skill under fsys's "skilldata" root, writes it to
// destDir, and creates symlinks from each toolDir to the canonical skill
// directory. Once every skill is in place, it deletes the skills an earlier
// install recorded that the catalog no longer has, so a skill the catalog
// renamed or retired doesn't linger beside its replacement.
func Install(ctx context.Context, fsys fs.FS, destDir string, toolDirs []string) (result InstallResult, err error) {
	entries, err := fs.ReadDir(fsys, "skilldata")
	if err != nil {
		return result, fmt.Errorf("read skilldata: %w", err)
	}
	if err := os.MkdirAll(destDir, 0o755); err != nil {
		return result, fmt.Errorf("create dest dir %s: %w", destDir, err)
	}

	// Persist ownership even when a later skill fails, so a partial install
	// stays removable.
	owned, err := readManifest(destDir)
	if err != nil {
		return result, err
	}
	defer func() {
		if writeErr := writeManifest(destDir, owned); writeErr != nil && err == nil {
			err = fmt.Errorf("record installed skills: %w", writeErr)
		}
	}()

	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return result, err
		}
		if !entry.IsDir() {
			continue
		}
		name := entry.Name()
		if !validSkillName(name) {
			return result, fmt.Errorf("invalid skill name %q", name)
		}
		skillDir := filepath.Join(destDir, name)
		tmpDir := skillDir + ".tmp"
		if err := os.RemoveAll(tmpDir); err != nil {
			return result, fmt.Errorf("clear stale tmp %s: %w", tmpDir, err)
		}
		if err := os.MkdirAll(tmpDir, 0o755); err != nil {
			return result, fmt.Errorf("create tmp dir %s: %w", tmpDir, err)
		}
		if err := extractSkillFS(fsys, name, tmpDir); err != nil {
			os.RemoveAll(tmpDir)
			return result, fmt.Errorf("extract %s: %w", name, err)
		}
		if err := os.RemoveAll(skillDir); err != nil {
			os.RemoveAll(tmpDir)
			return result, fmt.Errorf("remove old skill dir %s: %w", skillDir, err)
		}
		if err := os.Rename(tmpDir, skillDir); err != nil {
			os.RemoveAll(tmpDir)
			return result, fmt.Errorf("install %s: %w", skillDir, err)
		}
		if !slices.Contains(owned, name) {
			owned = append(owned, name)
		}
		data, _ := fs.ReadFile(fsys, "skilldata/"+name+"/SKILL.md")
		meta := parseFrontmatter(data)
		result.Skills = append(result.Skills, InstalledSkill{
			Name:        name,
			Description: meta.Description,
			Path:        skillDir,
		})

		for _, td := range toolDirs {
			linkPath := filepath.Join(td, name)
			if err := removeIfSymlink(linkPath); err != nil {
				return result, fmt.Errorf("clear existing %s: %w", linkPath, err)
			}
			if err := os.Symlink(skillDir, linkPath); err != nil {
				return result, fmt.Errorf("symlink %s → %s: %w", linkPath, skillDir, err)
			}
			result.Links = append(result.Links, LinkInfo{
				Skill:    name,
				LinkPath: linkPath,
			})
		}
	}

	owned, err = pruneRetired(ctx, destDir, toolDirs, owned, result.Skills, &result)
	return result, err
}

// pruneRetired deletes the skills in owned that this install did not write,
// with their links, and returns what amctl still owns. It runs only after a
// complete install, so a failed download or extraction never costs the user
// a skill. Only skills amctl recorded are candidates: ones the user put in
// destDir themselves are never touched.
func pruneRetired(ctx context.Context, destDir string, toolDirs, owned []string, installed []InstalledSkill, result *InstallResult) ([]string, error) {
	kept := make([]string, 0, len(owned))
	for i, name := range owned {
		if slices.ContainsFunc(installed, func(s InstalledSkill) bool { return s.Name == name }) {
			kept = append(kept, name)
			continue
		}
		if err := ctx.Err(); err != nil {
			return append(kept, owned[i:]...), err
		}
		skillDir := filepath.Join(destDir, name)
		links, err := scrubLinks(skillDir, name, toolDirs)
		result.RemovedLinks = append(result.RemovedLinks, links...)
		if err != nil {
			return append(kept, owned[i:]...), err
		}
		if _, statErr := os.Stat(skillDir); statErr == nil {
			if err := os.RemoveAll(skillDir); err != nil {
				return append(kept, owned[i:]...), fmt.Errorf("remove retired skill %s: %w", skillDir, err)
			}
			result.RemovedSkills = append(result.RemovedSkills, name)
		}
	}
	return kept, nil
}

// List enumerates the catalog from fsys (the remote source) and overlays
// installed/linked status from destDir and toolDirs.
func List(ctx context.Context, fsys fs.FS, destDir string, toolDirs []string) ([]SkillInfo, error) {
	entries, err := fs.ReadDir(fsys, "skilldata")
	if err != nil {
		return nil, fmt.Errorf("read skilldata: %w", err)
	}

	var infos []SkillInfo
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if !entry.IsDir() {
			continue
		}
		name := entry.Name()
		data, _ := fs.ReadFile(fsys, "skilldata/"+name+"/SKILL.md")
		meta := parseFrontmatter(data)

		info := SkillInfo{
			Name:        name,
			Description: meta.Description,
		}

		skillDir := filepath.Join(destDir, name)
		if _, err := os.Stat(skillDir); err == nil {
			info.Path = skillDir
			info.NativeTools = append(info.NativeTools, KnownNativeTools...)
		}

		for _, td := range toolDirs {
			linkPath := filepath.Join(td, name)
			target, err := os.Readlink(linkPath)
			if err != nil {
				continue
			}
			if target == skillDir {
				info.ActiveLinks = append(info.ActiveLinks, linkPath)
			}
		}

		infos = append(infos, info)
	}
	return infos, nil
}

// Remove deletes the skills amctl installed into destDir, as recorded in the
// manifest, stopping if ctx is cancelled between skills; and scrubs any symlinks in toolDirs that point at them. Skill
// directories amctl has no record of are reported as unmanaged and left
// alone. Disk-only — no network access.
func Remove(ctx context.Context, destDir string, toolDirs []string) (RemoveResult, error) {
	var result RemoveResult

	owned, err := readManifest(destDir)
	if err != nil {
		return result, err
	}

	unmanaged, err := unmanagedSkills(destDir, owned)
	if err != nil {
		return result, err
	}
	result.UnmanagedSkills = unmanaged

	for _, name := range owned {
		if err := ctx.Err(); err != nil {
			return result, err
		}
		skillDir := filepath.Join(destDir, name)

		links, err := scrubLinks(skillDir, name, toolDirs)
		result.RemovedLinks = append(result.RemovedLinks, links...)
		if err != nil {
			return result, err
		}

		// A record can outlive its directory when the user deletes one by
		// hand; dropping the claim is all that is left to do.
		if _, err := os.Stat(skillDir); err != nil {
			continue
		}
		if err := os.RemoveAll(skillDir); err != nil {
			return result, fmt.Errorf("remove skill dir %s: %w", skillDir, err)
		}
		result.RemovedSkills = append(result.RemovedSkills, name)
	}

	if err := writeManifest(destDir, nil); err != nil {
		return result, fmt.Errorf("update install record: %w", err)
	}
	return result, nil
}

// unmanagedSkills lists the skill directories in destDir that amctl has no
// install record for, so Remove can report what it deliberately left alone.
func unmanagedSkills(destDir string, owned []string) ([]string, error) {
	entries, err := os.ReadDir(destDir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("read dest dir: %w", err)
	}

	var names []string
	for _, entry := range entries {
		name := entry.Name()
		if !entry.IsDir() || slices.Contains(owned, name) {
			continue
		}
		if _, err := os.Stat(filepath.Join(destDir, name, "SKILL.md")); err != nil {
			continue
		}
		names = append(names, name)
	}
	return names, nil
}

// scrubLinks removes the symlinks in toolDirs that point at skillDir,
// including ones left dangling by a directory the user deleted by hand.
func scrubLinks(skillDir, name string, toolDirs []string) ([]string, error) {
	var removed []string
	for _, td := range toolDirs {
		linkPath := filepath.Join(td, name)
		target, err := os.Readlink(linkPath)
		if err != nil || filepath.Clean(target) != skillDir {
			continue
		}
		if err := os.Remove(linkPath); err != nil {
			return removed, fmt.Errorf("remove symlink %s: %w", linkPath, err)
		}
		removed = append(removed, linkPath)
	}
	return removed, nil
}

// extractSkillFS copies every regular file under skilldata/<name> in fsys
// to destDir, preserving subdirectory structure.
func extractSkillFS(fsys fs.FS, name, destDir string) error {
	root := "skilldata/" + name
	return fs.WalkDir(fsys, root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		if !validSkillRelPath(filepath.ToSlash(rel)) {
			return fmt.Errorf("invalid skill file path %q", rel)
		}
		data, err := fs.ReadFile(fsys, p)
		if err != nil {
			return err
		}
		out := filepath.Join(destDir, rel)
		cleanedDest := filepath.Clean(destDir) + string(filepath.Separator)
		if !strings.HasPrefix(filepath.Clean(out), cleanedDest) {
			return fmt.Errorf("skill file %q escapes destination", rel)
		}
		if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
			return err
		}
		return os.WriteFile(out, data, 0o644)
	})
}

func removeIfSymlink(path string) error {
	fi, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if fi.Mode()&os.ModeSymlink != 0 {
		return os.Remove(path)
	}
	return fmt.Errorf("%s exists and is not a symlink; remove it manually", path)
}

func parseFrontmatter(data []byte) SkillMeta {
	content := string(data)
	if !strings.HasPrefix(content, "---\n") {
		return SkillMeta{}
	}
	end := strings.Index(content[4:], "\n---")
	if end < 0 {
		return SkillMeta{}
	}
	var meta SkillMeta
	if err := yaml.Unmarshal([]byte(content[4:4+end]), &meta); err != nil {
		return SkillMeta{}
	}
	return meta
}
