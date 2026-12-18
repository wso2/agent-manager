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
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"testing/fstest"
)

const skillFrontmatter = "---\nname: use-amctl\ndescription: test description\n---\n\nbody"

func fakeFS(t *testing.T) fs.FS {
	t.Helper()
	return fstest.MapFS{
		"skilldata/use-amctl/SKILL.md": &fstest.MapFile{
			Data: []byte(skillFrontmatter),
			Mode: 0o644,
		},
		"skilldata/use-amctl/references/extra.md": &fstest.MapFile{
			Data: []byte("extra content"),
			Mode: 0o644,
		},
	}
}

// writeSkillDir creates a skill directory in dest that amctl did not install.
func writeSkillDir(t *testing.T, dest, name string) string {
	t.Helper()
	dir := filepath.Join(dest, name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte(skillFrontmatter), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestDetectToolDirs_FindsExisting(t *testing.T) {
	home := t.TempDir()
	claudeDir := filepath.Join(home, ".claude", "skills")
	if err := os.MkdirAll(claudeDir, 0o755); err != nil {
		t.Fatal(err)
	}

	dirs := DetectToolDirs(home)
	if len(dirs) != 1 {
		t.Fatalf("expected 1 dir, got %d: %v", len(dirs), dirs)
	}
	if dirs[0] != claudeDir {
		t.Errorf("dir = %q, want %q", dirs[0], claudeDir)
	}
}

func TestDetectToolDirs_SkipsMissing(t *testing.T) {
	home := t.TempDir()
	dirs := DetectToolDirs(home)
	if len(dirs) != 0 {
		t.Errorf("expected 0 dirs, got %d: %v", len(dirs), dirs)
	}
}

func TestDetectToolDirs_FindsMultiple(t *testing.T) {
	home := t.TempDir()
	for _, rel := range []string{".claude/skills", ".cursor/skills"} {
		if err := os.MkdirAll(filepath.Join(home, rel), 0o755); err != nil {
			t.Fatal(err)
		}
	}

	dirs := DetectToolDirs(home)
	if len(dirs) != 2 {
		t.Fatalf("expected 2 dirs, got %d: %v", len(dirs), dirs)
	}
}

func TestInstall_ExtractsAndLinks(t *testing.T) {
	dest := t.TempDir()
	toolDir := t.TempDir()

	result, err := Install(context.Background(), fakeFS(t), dest, []string{toolDir})
	if err != nil {
		t.Fatalf("Install failed: %v", err)
	}
	if len(result.Skills) != 1 {
		t.Fatalf("expected 1 skill, got %d", len(result.Skills))
	}
	if result.Skills[0].Name != "use-amctl" {
		t.Errorf("skill name = %q, want use-amctl", result.Skills[0].Name)
	}

	skillMD := filepath.Join(dest, "use-amctl", "SKILL.md")
	if _, err := os.Stat(skillMD); err != nil {
		t.Errorf("SKILL.md not found at %s: %v", skillMD, err)
	}
	nested := filepath.Join(dest, "use-amctl", "references", "extra.md")
	if _, err := os.Stat(nested); err != nil {
		t.Errorf("nested file not found at %s: %v", nested, err)
	}

	linkPath := filepath.Join(toolDir, "use-amctl")
	target, err := os.Readlink(linkPath)
	if err != nil {
		t.Fatalf("expected symlink at %s: %v", linkPath, err)
	}
	expectedTarget := filepath.Join(dest, "use-amctl")
	if target != expectedTarget {
		t.Errorf("symlink target = %q, want %q", target, expectedTarget)
	}

	if len(result.Links) != 1 {
		t.Fatalf("expected 1 link, got %d", len(result.Links))
	}
}

func TestInstall_Idempotent(t *testing.T) {
	dest := t.TempDir()
	toolDir := t.TempDir()

	if _, err := Install(context.Background(), fakeFS(t), dest, []string{toolDir}); err != nil {
		t.Fatalf("first Install failed: %v", err)
	}
	result, err := Install(context.Background(), fakeFS(t), dest, []string{toolDir})
	if err != nil {
		t.Fatalf("second Install failed: %v", err)
	}
	if len(result.Skills) != 1 {
		t.Fatalf("expected 1 skill after second install, got %d", len(result.Skills))
	}
}

func TestInstall_RemovesStaleFilesOnReinstall(t *testing.T) {
	dest := t.TempDir()

	oldFS := fstest.MapFS{
		"skilldata/use-amctl/SKILL.md": &fstest.MapFile{
			Data: []byte(skillFrontmatter),
			Mode: 0o644,
		},
		"skilldata/use-amctl/old-file.md": &fstest.MapFile{
			Data: []byte("will be removed"),
			Mode: 0o644,
		},
	}
	if _, err := Install(context.Background(), oldFS, dest, nil); err != nil {
		t.Fatalf("first Install failed: %v", err)
	}
	stale := filepath.Join(dest, "use-amctl", "old-file.md")
	if _, err := os.Stat(stale); err != nil {
		t.Fatalf("expected stale file present after first install: %v", err)
	}

	if _, err := Install(context.Background(), fakeFS(t), dest, nil); err != nil {
		t.Fatalf("second Install failed: %v", err)
	}
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Errorf("stale file should be removed after reinstall, stat err = %v", err)
	}
	if _, err := os.Stat(filepath.Join(dest, "use-amctl", "references", "extra.md")); err != nil {
		t.Errorf("new file missing after reinstall: %v", err)
	}
}

func TestInstall_NoToolDirs(t *testing.T) {
	dest := t.TempDir()

	result, err := Install(context.Background(), fakeFS(t), dest, nil)
	if err != nil {
		t.Fatalf("Install failed: %v", err)
	}
	if len(result.Skills) != 1 {
		t.Fatalf("expected 1 skill, got %d", len(result.Skills))
	}
	if len(result.Links) != 0 {
		t.Errorf("expected 0 links, got %d", len(result.Links))
	}
}

func TestRemove_CleansUpSymlinksAndDirs(t *testing.T) {
	dest := t.TempDir()
	toolDir := t.TempDir()

	if _, err := Install(context.Background(), fakeFS(t), dest, []string{toolDir}); err != nil {
		t.Fatalf("Install failed: %v", err)
	}

	result, err := Remove(context.Background(), dest, []string{toolDir})
	if err != nil {
		t.Fatalf("Remove failed: %v", err)
	}
	if len(result.RemovedSkills) != 1 || result.RemovedSkills[0] != "use-amctl" {
		t.Errorf("removed skills = %v, want [use-amctl]", result.RemovedSkills)
	}
	if len(result.RemovedLinks) != 1 {
		t.Errorf("removed links = %v, want 1 entry", result.RemovedLinks)
	}

	if _, err := os.Stat(filepath.Join(dest, "use-amctl")); !os.IsNotExist(err) {
		t.Error("canonical dir should be removed")
	}
	if _, err := os.Lstat(filepath.Join(toolDir, "use-amctl")); !os.IsNotExist(err) {
		t.Error("symlink should be removed")
	}
}

func TestRemove_NothingInstalled(t *testing.T) {
	dest := t.TempDir()
	toolDir := t.TempDir()

	result, err := Remove(context.Background(), dest, []string{toolDir})
	if err != nil {
		t.Fatalf("Remove failed: %v", err)
	}
	if len(result.RemovedSkills) != 0 {
		t.Errorf("expected 0 removed skills, got %d", len(result.RemovedSkills))
	}
}

func TestRemove_DestDirDoesNotExist(t *testing.T) {
	// dest path that doesn't exist at all; Remove should no-op cleanly.
	dest := filepath.Join(t.TempDir(), "does-not-exist")
	result, err := Remove(context.Background(), dest, nil)
	if err != nil {
		t.Fatalf("Remove failed: %v", err)
	}
	if len(result.RemovedSkills) != 0 {
		t.Errorf("expected 0 removed skills, got %d", len(result.RemovedSkills))
	}
}

func TestList_BeforeAndAfterInstall(t *testing.T) {
	dest := t.TempDir()
	toolDir := t.TempDir()
	fsys := fakeFS(t)

	infos, err := List(context.Background(), fsys, dest, []string{toolDir})
	if err != nil {
		t.Fatalf("List before install failed: %v", err)
	}
	if len(infos) != 1 {
		t.Fatalf("expected 1 remote skill, got %d", len(infos))
	}
	if infos[0].Name != "use-amctl" {
		t.Errorf("name = %q, want use-amctl", infos[0].Name)
	}
	if infos[0].Description != "test description" {
		t.Errorf("description = %q, want %q", infos[0].Description, "test description")
	}
	if infos[0].Path != "" {
		t.Errorf("Path should be empty before install, got %q", infos[0].Path)
	}
	if len(infos[0].ActiveLinks) != 0 {
		t.Errorf("ActiveLinks should be empty before install, got %v", infos[0].ActiveLinks)
	}
	if len(infos[0].NativeTools) != 0 {
		t.Errorf("NativeTools should be empty before install, got %v", infos[0].NativeTools)
	}

	if _, err := Install(context.Background(), fsys, dest, []string{toolDir}); err != nil {
		t.Fatalf("Install failed: %v", err)
	}

	infos, err = List(context.Background(), fsys, dest, []string{toolDir})
	if err != nil {
		t.Fatalf("List after install failed: %v", err)
	}
	if len(infos) != 1 {
		t.Fatalf("expected 1 skill, got %d", len(infos))
	}
	wantPath := filepath.Join(dest, "use-amctl")
	if infos[0].Path != wantPath {
		t.Errorf("Path = %q, want %q", infos[0].Path, wantPath)
	}
	if len(infos[0].ActiveLinks) != 1 {
		t.Errorf("expected 1 active link, got %d", len(infos[0].ActiveLinks))
	}
	if len(infos[0].NativeTools) != len(KnownNativeTools) {
		t.Errorf("expected %d native tools, got %v", len(KnownNativeTools), infos[0].NativeTools)
	}
}

func TestRemove_SkipsNonAmctlSymlinks(t *testing.T) {
	dest := t.TempDir()
	toolDir := t.TempDir()

	// Pre-populate destDir with a non-skills directory so Remove finds nothing
	// matching its discovery rule (no SKILL.md inside).
	if err := os.MkdirAll(filepath.Join(dest, "scratch"), 0o755); err != nil {
		t.Fatal(err)
	}

	// User-created content in the tool dir (real directory, not a symlink).
	userDir := filepath.Join(toolDir, "use-amctl")
	if err := os.MkdirAll(userDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(userDir, "SKILL.md"), []byte("custom"), 0o644); err != nil {
		t.Fatal(err)
	}

	result, err := Remove(context.Background(), dest, []string{toolDir})
	if err != nil {
		t.Fatalf("Remove failed: %v", err)
	}
	if len(result.RemovedLinks) != 0 {
		t.Errorf("should not remove user content, got removed links: %v", result.RemovedLinks)
	}
	if _, err := os.Stat(filepath.Join(userDir, "SKILL.md")); err != nil {
		t.Error("user content should still exist")
	}
}

func TestRemove_LeavesSkillsAmctlDidNotInstall(t *testing.T) {
	dest := t.TempDir()

	foreign := writeSkillDir(t, dest, "legible-code")

	if _, err := Install(context.Background(), fakeFS(t), dest, nil); err != nil {
		t.Fatalf("Install failed: %v", err)
	}

	result, err := Remove(context.Background(), dest, nil)
	if err != nil {
		t.Fatalf("Remove failed: %v", err)
	}
	if len(result.RemovedSkills) != 1 || result.RemovedSkills[0] != "use-amctl" {
		t.Errorf("removed skills = %v, want [use-amctl]", result.RemovedSkills)
	}
	if _, err := os.Stat(filepath.Join(foreign, "SKILL.md")); err != nil {
		t.Errorf("skill amctl did not install should survive: %v", err)
	}
	if len(result.UnmanagedSkills) != 1 || result.UnmanagedSkills[0] != "legible-code" {
		t.Errorf("unmanaged skills = %v, want [legible-code]", result.UnmanagedSkills)
	}
}

func TestRemove_WithoutManifestRemovesNothing(t *testing.T) {
	dest := t.TempDir()

	skillDir := writeSkillDir(t, dest, "skill-creator")

	result, err := Remove(context.Background(), dest, nil)
	if err != nil {
		t.Fatalf("Remove failed: %v", err)
	}
	if len(result.RemovedSkills) != 0 {
		t.Errorf("removed skills = %v, want none without an install record", result.RemovedSkills)
	}
	if _, err := os.Stat(filepath.Join(skillDir, "SKILL.md")); err != nil {
		t.Errorf("skill dir should survive: %v", err)
	}
}

func TestRemove_ForgetsSkillsItRemoved(t *testing.T) {
	dest := t.TempDir()

	if _, err := Install(context.Background(), fakeFS(t), dest, nil); err != nil {
		t.Fatalf("Install failed: %v", err)
	}
	if _, err := Remove(context.Background(), dest, nil); err != nil {
		t.Fatalf("first Remove failed: %v", err)
	}

	// A skill re-created by hand under the old name is no longer amctl's.
	writeSkillDir(t, dest, "use-amctl")

	result, err := Remove(context.Background(), dest, nil)
	if err != nil {
		t.Fatalf("second Remove failed: %v", err)
	}
	if len(result.RemovedSkills) != 0 {
		t.Errorf("removed skills = %v, want none after the manifest was cleared", result.RemovedSkills)
	}
}

func TestRemove_ReleasesRecordForDirDeletedByHand(t *testing.T) {
	dest := t.TempDir()
	toolDir := t.TempDir()

	if _, err := Install(context.Background(), fakeFS(t), dest, []string{toolDir}); err != nil {
		t.Fatalf("Install failed: %v", err)
	}
	if err := os.RemoveAll(filepath.Join(dest, "use-amctl")); err != nil {
		t.Fatal(err)
	}

	result, err := Remove(context.Background(), dest, []string{toolDir})
	if err != nil {
		t.Fatalf("Remove failed: %v", err)
	}
	if len(result.RemovedSkills) != 0 {
		t.Errorf("removed skills = %v, want none — the directory was already gone", result.RemovedSkills)
	}
	if len(result.RemovedLinks) != 1 {
		t.Errorf("removed links = %v, want the dangling link scrubbed", result.RemovedLinks)
	}
	if _, err := os.Lstat(filepath.Join(toolDir, "use-amctl")); !os.IsNotExist(err) {
		t.Error("dangling symlink should be removed")
	}

	// The stale claim is released, so a hand-made skill of the same name is safe.
	writeSkillDir(t, dest, "use-amctl")
	result, err = Remove(context.Background(), dest, nil)
	if err != nil {
		t.Fatalf("second Remove failed: %v", err)
	}
	if len(result.RemovedSkills) != 0 {
		t.Errorf("removed skills = %v, want none after the claim was released", result.RemovedSkills)
	}
}

func TestRemove_UnreadableManifestDeletesNothing(t *testing.T) {
	dest := t.TempDir()

	if _, err := Install(context.Background(), fakeFS(t), dest, nil); err != nil {
		t.Fatalf("Install failed: %v", err)
	}
	manifestPath := filepath.Join(dest, manifestName)
	if err := os.WriteFile(manifestPath, []byte("{not json"), 0o644); err != nil {
		t.Fatal(err)
	}

	result, err := Remove(context.Background(), dest, nil)
	if err == nil {
		t.Fatal("expected an error for a manifest that exists but cannot be parsed")
	}
	if len(result.RemovedSkills) != 0 {
		t.Errorf("removed skills = %v, want none", result.RemovedSkills)
	}
	if _, err := os.Stat(filepath.Join(dest, "use-amctl", "SKILL.md")); err != nil {
		t.Errorf("skill should survive an unreadable record: %v", err)
	}
	if _, err := os.Stat(manifestPath); err != nil {
		t.Errorf("the record itself should survive: %v", err)
	}
}

func TestRemove_StopsOnCancelledContext(t *testing.T) {
	dest := t.TempDir()

	if _, err := Install(context.Background(), fakeFS(t), dest, nil); err != nil {
		t.Fatalf("Install failed: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	if _, err := Remove(ctx, dest, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("Remove error = %v, want context.Canceled", err)
	}
	if _, err := os.Stat(filepath.Join(dest, "use-amctl", "SKILL.md")); err != nil {
		t.Errorf("skill should survive a cancelled remove: %v", err)
	}
}

// catalogFS is a remote catalog holding one skill per name.
func catalogFS(names ...string) fs.FS {
	files := fstest.MapFS{}
	for _, name := range names {
		files["skilldata/"+name+"/SKILL.md"] = &fstest.MapFile{
			Data: []byte("---\nname: " + name + "\ndescription: test description\n---\n\nbody"),
			Mode: 0o644,
		}
	}
	return files
}

func TestInstall_RemovesSkillsTheCatalogRetired(t *testing.T) {
	dest := t.TempDir()
	toolDir := t.TempDir()

	if _, err := Install(context.Background(), catalogFS("manage-agent"), dest, []string{toolDir}); err != nil {
		t.Fatalf("first Install failed: %v", err)
	}

	result, err := Install(context.Background(), catalogFS("agent-control-plane"), dest, []string{toolDir})
	if err != nil {
		t.Fatalf("second Install failed: %v", err)
	}

	if len(result.RemovedSkills) != 1 || result.RemovedSkills[0] != "manage-agent" {
		t.Errorf("removed skills = %v, want [manage-agent]", result.RemovedSkills)
	}
	retiredLink := filepath.Join(toolDir, "manage-agent")
	if len(result.RemovedLinks) != 1 || result.RemovedLinks[0] != retiredLink {
		t.Errorf("removed links = %v, want [%s]", result.RemovedLinks, retiredLink)
	}
	if _, err := os.Stat(filepath.Join(dest, "manage-agent")); !os.IsNotExist(err) {
		t.Errorf("retired skill dir should be gone, stat err = %v", err)
	}
	if _, err := os.Lstat(retiredLink); !os.IsNotExist(err) {
		t.Errorf("retired skill link should be gone, lstat err = %v", err)
	}
	if _, err := os.Stat(filepath.Join(dest, "agent-control-plane", "SKILL.md")); err != nil {
		t.Errorf("new skill should be installed: %v", err)
	}

	owned, err := readManifest(dest)
	if err != nil {
		t.Fatalf("readManifest: %v", err)
	}
	if len(owned) != 1 || owned[0] != "agent-control-plane" {
		t.Errorf("install record = %v, want [agent-control-plane]", owned)
	}
}

func TestInstall_KeepsSkillsAmctlDidNotInstall(t *testing.T) {
	dest := t.TempDir()
	foreign := writeSkillDir(t, dest, "legible-code")

	result, err := Install(context.Background(), fakeFS(t), dest, nil)
	if err != nil {
		t.Fatalf("Install failed: %v", err)
	}
	if len(result.RemovedSkills) != 0 {
		t.Errorf("removed skills = %v, want none", result.RemovedSkills)
	}
	if _, err := os.Stat(filepath.Join(foreign, "SKILL.md")); err != nil {
		t.Errorf("skill amctl did not install should survive: %v", err)
	}
}

func TestInstall_FailedInstallKeepsRetiredSkills(t *testing.T) {
	dest := t.TempDir()
	toolDir := t.TempDir()

	if _, err := Install(context.Background(), catalogFS("manage-agent"), dest, []string{toolDir}); err != nil {
		t.Fatalf("first Install failed: %v", err)
	}
	// A real directory where the new skill's link should go makes the
	// install fail part-way.
	if err := os.MkdirAll(filepath.Join(toolDir, "agent-control-plane"), 0o755); err != nil {
		t.Fatal(err)
	}

	result, err := Install(context.Background(), catalogFS("agent-control-plane"), dest, []string{toolDir})
	if err == nil {
		t.Fatal("second Install should fail on the blocked link")
	}
	if len(result.RemovedSkills) != 0 {
		t.Errorf("removed skills = %v, want none after a failed install", result.RemovedSkills)
	}
	if _, err := os.Stat(filepath.Join(dest, "manage-agent", "SKILL.md")); err != nil {
		t.Errorf("retired skill should survive a failed install: %v", err)
	}

	owned, err := readManifest(dest)
	if err != nil {
		t.Fatalf("readManifest: %v", err)
	}
	for _, name := range []string{"agent-control-plane", "manage-agent"} {
		found := false
		for _, o := range owned {
			found = found || o == name
		}
		if !found {
			t.Errorf("install record = %v, want it to keep %s", owned, name)
		}
	}
}
