// Copyright 2019 The Go Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// setAndroidAPIFlag makes the test run as if -androidapi was set to api
// or, if set is false, as if the flag was not set. The previous state is
// restored when the test ends.
func setAndroidAPIFlag(t *testing.T, api int, set bool) {
	t.Helper()
	oldAPI, oldSet := buildAndroidAPI, buildAndroidAPISet
	t.Cleanup(func() {
		buildAndroidAPI, buildAndroidAPISet = oldAPI, oldSet
	})
	buildAndroidAPI, buildAndroidAPISet = api, set
}

// writeMockNDK creates in dir the parts of an NDK that envInit looks at:
// its version, the API levels and ABIs it supports, and empty files where
// the compilers are.
func writeMockNDK(t *testing.T, dir, version, platforms, abis string) {
	t.Helper()
	toolchain := ndk.Toolchain("arm") // the compilers are the same for all architectures
	files := map[string]string{
		filepath.Join(dir, "source.properties"):      "Pkg.Revision = " + version,
		filepath.Join(dir, "meta", "platforms.json"): platforms,
		filepath.Join(dir, "meta", "abis.json"):      abis,
		toolchain.Path(dir, "clang"):                 "",
		toolchain.Path(dir, "clang++"):               "",
	}
	for path, data := range files {
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(data), 0644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestBuildEnvInitCleanup(t *testing.T) {
	// Prepare an incomplete NDK without a compiler so that environment
	// initialization fails after creating the work directory.
	ndkRoot := t.TempDir()
	metaDir := filepath.Join(ndkRoot, "meta")
	if err := os.Mkdir(metaDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(metaDir, "platforms.json"), []byte(`{"min":16,"max":32}`), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(metaDir, "abis.json"), []byte(`{}`), 0644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ANDROID_NDK_HOME", ndkRoot)

	oldBuildAndroidAPI := buildAndroidAPI
	oldBuildN := buildN
	oldBuildWork := buildWork
	oldTmpdir := tmpdir
	t.Cleanup(func() {
		buildAndroidAPI = oldBuildAndroidAPI
		buildN = oldBuildN
		buildWork = oldBuildWork
		tmpdir = oldTmpdir
	})
	buildAndroidAPI = minAndroidAPI
	buildN = false
	buildWork = false

	cleanup, err := buildEnvInit(nil)
	workDir := tmpdir
	t.Cleanup(func() { os.RemoveAll(workDir) })
	if err == nil {
		if cleanup != nil {
			cleanup()
		}
		t.Fatal("buildEnvInit succeeded with an NDK missing its compiler")
	}
	if cleanup != nil {
		t.Fatal("buildEnvInit returned a cleanup function with an error")
	}
	if _, err := os.Stat(tmpdir); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("work directory still exists after buildEnvInit failed: %v", err)
	}
}

func TestNdkRoot(t *testing.T) {
	home, err := os.MkdirTemp("", "gomobile-test-")
	if err != nil {
		t.Fatal(err)
	}

	homeorig := os.Getenv("ANDROID_HOME")
	os.Unsetenv("ANDROID_HOME")
	ndkhomeorig := os.Getenv("ANDROID_NDK_HOME")
	os.Unsetenv("ANDROID_NDK_HOME")

	defer func() {
		os.Setenv("ANDROID_HOME", homeorig)
		os.Setenv("ANDROID_NDK_HOME", ndkhomeorig)
		os.RemoveAll(home)
	}()

	makeMockNDK := func(path, version, platforms, abis string) string {
		dir := filepath.Join(home, path)
		if err := os.Mkdir(dir, 0755); err != nil {
			t.Fatalf("couldn't mkdir %q", dir)
		}
		propertiesPath := filepath.Join(dir, "source.properties")
		propertiesData := []byte("Pkg.Revision = " + version)
		if err := os.WriteFile(propertiesPath, propertiesData, 0644); err != nil {
			t.Fatalf("couldn't write source.properties: %v", err)
		}
		metaDir := filepath.Join(dir, "meta")
		if err := os.Mkdir(metaDir, 0755); err != nil {
			t.Fatalf("couldn't mkdir %q", metaDir)
		}
		platformsPath := filepath.Join(metaDir, "platforms.json")
		platformsData := []byte(platforms)
		if err := os.WriteFile(platformsPath, platformsData, 0644); err != nil {
			t.Fatalf("couldn't write platforms.json: %v", err)
		}
		abisPath := filepath.Join(metaDir, "abis.json")
		abisData := []byte(abis)
		if err := os.WriteFile(abisPath, abisData, 0644); err != nil {
			t.Fatalf("couldn't populate abis.json: %v", err)
		}
		return dir
	}

	t.Run("no NDK in the default location", func(t *testing.T) {
		os.Setenv("ANDROID_HOME", home)
		defer os.Unsetenv("ANDROID_HOME")
		if ndk, err := ndkRoot(); err == nil {
			t.Errorf("expected error but got %q", ndk)
		}
	})

	t.Run("NDK location is set but is wrong", func(t *testing.T) {
		os.Setenv("ANDROID_NDK_HOME", filepath.Join(home, "no-such-path"))
		defer os.Unsetenv("ANDROID_NDK_HOME")
		if ndk, err := ndkRoot(); err == nil {
			t.Errorf("expected error but got %q", ndk)
		}
	})

	t.Run("Two NDKs installed", func(t *testing.T) {
		// Default path for pre-side-by-side NDKs.
		sdkNDK := makeMockNDK("ndk-bundle", "fake-version", `{"min":16,"max":32}`, "{}")
		defer os.RemoveAll(sdkNDK)
		// Arbitrary location for testing ANDROID_NDK_HOME.
		envNDK := makeMockNDK("custom-location", "fake-version", `{"min":16,"max":32}`, "{}")

		// ANDROID_NDK_HOME is sufficient.
		os.Setenv("ANDROID_NDK_HOME", envNDK)
		if ndk, err := ndkRoot(); ndk != envNDK {
			t.Errorf("got (%q, %v) want (%q, nil)", ndk, err, envNDK)
		}

		// ANDROID_NDK_HOME takes precedence over ANDROID_HOME.
		os.Setenv("ANDROID_HOME", home)
		if ndk, err := ndkRoot(); ndk != envNDK {
			t.Errorf("got (%q, %v) want (%q, nil)", ndk, err, envNDK)
		}

		// ANDROID_NDK_HOME is respected even if there is no NDK there.
		os.RemoveAll(envNDK)
		if ndk, err := ndkRoot(); err == nil {
			t.Errorf("expected error but got %q", ndk)
		}

		// ANDROID_HOME is used if ANDROID_NDK_HOME is not set.
		os.Unsetenv("ANDROID_NDK_HOME")
		if ndk, err := ndkRoot(); ndk != sdkNDK {
			t.Errorf("got (%q, %v) want (%q, nil)", ndk, err, envNDK)
		}
	})

	t.Run("API level not set", func(t *testing.T) {
		// NDK r29 supports API levels 21 to 35. A build that does not
		// pass -androidapi must be able to use it. See golang/go#83044.
		setAndroidAPIFlag(t, 0, false)

		abis := `{"arm64-v8a": {}, "armeabi-v7a": {}, "x86": {}, "x86_64": {}}`
		currentNDK := makeMockNDK("current-ndk", "29.0.14206865", `{"min":21,"max":35}`, abis)
		defer os.RemoveAll(currentNDK)

		os.Setenv("ANDROID_NDK_HOME", currentNDK)
		defer os.Unsetenv("ANDROID_NDK_HOME")
		if ndk, err := ndkRoot(); ndk != currentNDK || err != nil {
			t.Errorf("got (%q, %v) want (%q, nil)", ndk, err, currentNDK)
		}
	})

	t.Run("Modern 'side-by-side' NDK selection", func(t *testing.T) {
		defer func() {
			buildAndroidAPI = minAndroidAPI
			buildAndroidAPISet = false
		}()

		ndkForest := filepath.Join(home, "ndk")
		if err := os.Mkdir(ndkForest, 0755); err != nil {
			t.Fatalf("couldn't mkdir %q", ndkForest)
		}

		path := filepath.Join("ndk", "newer")
		platforms := `{"min":19,"max":32}`
		abis := `{"arm64-v8a": {}, "armeabi-v7a": {}, "x86_64": {}}`
		version := "17.10.0"
		newerNDK := makeMockNDK(path, version, platforms, abis)

		path = filepath.Join("ndk", "older")
		platforms = `{"min":16,"max":31}`
		abis = `{"arm64-v8a": {}, "armeabi-v7a": {}, "x86": {}}`
		version = "17.9.0"
		olderNDK := makeMockNDK(path, version, platforms, abis)

		testCases := []struct {
			api         int
			targets     []targetInfo
			wantNDKRoot string
		}{
			{0, nil, ""},
			{15, nil, ""},
			{16, nil, olderNDK},
			{16, []targetInfo{{"android", "arm"}}, olderNDK},
			{16, []targetInfo{{"android", "arm"}, {"android", "arm64"}}, olderNDK},
			{16, []targetInfo{{"android", "x86_64"}}, ""},
			{19, nil, newerNDK},
			{19, []targetInfo{{"android", "arm"}}, newerNDK},
			{19, []targetInfo{{"android", "arm"}, {"android", "arm64"}, {"android", "386"}}, olderNDK},
			{32, nil, newerNDK},
			{32, []targetInfo{{"android", "arm"}}, newerNDK},
			{32, []targetInfo{{"android", "386"}}, ""},
		}

		for i, tc := range testCases {
			t.Run(fmt.Sprintf("%d", i), func(t *testing.T) {
				buildAndroidAPI, buildAndroidAPISet = tc.api, true
				ndk, err := ndkRoot(tc.targets...)
				if len(tc.wantNDKRoot) != 0 {
					if ndk != tc.wantNDKRoot || err != nil {
						t.Errorf("got (%q, %v), want (%q, nil)", ndk, err, tc.wantNDKRoot)
					}
				} else if err == nil {
					t.Error("expected error")
				}
			})
		}

		// If -androidapi was not set, any level will do, so the newest
		// NDK that has all the targets is chosen.
		notSet := []struct {
			targets     []targetInfo
			wantNDKRoot string
		}{
			{nil, newerNDK},
			{[]targetInfo{{"android", "arm"}}, newerNDK},
			{[]targetInfo{{"android", "386"}}, olderNDK},
			{[]targetInfo{{"android", "arm"}, {"android", "386"}}, olderNDK},
			{[]targetInfo{{"android", "386"}, {"android", "amd64"}}, ""},
		}
		for i, tc := range notSet {
			t.Run(fmt.Sprintf("not set %d", i), func(t *testing.T) {
				buildAndroidAPI, buildAndroidAPISet = 0, false
				ndk, err := ndkRoot(tc.targets...)
				if len(tc.wantNDKRoot) != 0 {
					if ndk != tc.wantNDKRoot || err != nil {
						t.Errorf("got (%q, %v), want (%q, nil)", ndk, err, tc.wantNDKRoot)
					}
				} else if err == nil {
					t.Error("expected error")
				}
			})
		}
	})
}

func TestSetDefaultAndroidAPI(t *testing.T) {
	oldBuildN := buildN
	t.Cleanup(func() {
		buildN = oldBuildN
	})

	testCases := []struct {
		name      string
		set       bool   // whether -androidapi was set
		flag      int    // value of -androidapi
		dryRun    bool   // -n
		platforms string // meta/platforms.json of the NDK
		want      int
	}{
		{"current NDK", false, 0, false, `{"min":21,"max":35}`, 21},
		{"older NDK", false, 0, false, `{"min":19,"max":33}`, 19},
		{"NDK that still has the minimum", false, 0, false, `{"min":16,"max":32}`, 16},
		{"NDK reaching below the minimum", false, 0, false, `{"min":14,"max":24}`, minAndroidAPI},
		{"flag wins over the NDK", true, 24, false, `{"min":21,"max":35}`, 24},
		{"flag set to 0 is not a missing flag", true, 0, false, `{"min":21,"max":35}`, 0},
		{"dry run does not read the NDK", false, 0, true, "", minAndroidAPI},
		{"flag wins in a dry run", true, 24, true, "", 24},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			ndkRoot := t.TempDir()
			if tc.platforms != "" {
				metaDir := filepath.Join(ndkRoot, "meta")
				if err := os.Mkdir(metaDir, 0755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(metaDir, "platforms.json"), []byte(tc.platforms), 0644); err != nil {
					t.Fatal(err)
				}
			}
			setAndroidAPIFlag(t, tc.flag, tc.set)
			buildN = tc.dryRun
			if err := setDefaultAndroidAPI(ndkRoot); err != nil {
				t.Fatal(err)
			}
			if buildAndroidAPI != tc.want {
				t.Errorf("API level is %d, want %d", buildAndroidAPI, tc.want)
			}
		})
	}
}

// TestAndroidAPIFlag checks that the -androidapi flag records that it
// was set, whatever its value.
func TestAndroidAPIFlag(t *testing.T) {
	setAndroidAPIFlag(t, 0, false) // restore the flag when the test ends
	for _, cmd := range []*command{cmdBind, cmdBuild, cmdInstall} {
		f := cmd.flag.Lookup("androidapi")
		if f == nil {
			t.Fatalf("%s has no -androidapi flag", cmd.Name)
		}
		for _, api := range []int{0, 24} {
			buildAndroidAPI, buildAndroidAPISet = minAndroidAPI, false
			if err := f.Value.Set(fmt.Sprint(api)); err != nil {
				t.Fatal(err)
			}
			if buildAndroidAPI != api || !buildAndroidAPISet {
				t.Errorf("%s -androidapi=%d: level is %d, set is %v", cmd.Name, api, buildAndroidAPI, buildAndroidAPISet)
			}
		}
		buildAndroidAPI, buildAndroidAPISet = minAndroidAPI, false
		if err := f.Value.Set("x"); err == nil || buildAndroidAPISet {
			t.Errorf("%s -androidapi=x: error is %v, set is %v", cmd.Name, err, buildAndroidAPISet)
		}
	}
}

// restoreAndroidEnv restores the Android state that envInit sets
// when the test ends.
func restoreAndroidEnv(t *testing.T) {
	oldBuildN := buildN
	oldAndroidNDKRoot, oldAndroidNDKErr := androidNDKRoot, androidNDKErr
	oldAndroidEnv := androidEnv
	t.Cleanup(func() {
		buildN = oldBuildN
		androidNDKRoot, androidNDKErr = oldAndroidNDKRoot, oldAndroidNDKErr
		androidEnv = oldAndroidEnv
	})
}

// TestEnvInitAndroidAPIBelowMinimum checks that an -androidapi below the
// minimum is rejected. That includes 0, which is not the same as not
// setting the flag.
func TestEnvInitAndroidAPIBelowMinimum(t *testing.T) {
	restoreAndroidEnv(t)
	buildN = true

	targets := []targetInfo{{"android", "arm"}}
	for _, api := range []int{-1, 0, minAndroidAPI - 1} {
		setAndroidAPIFlag(t, api, true)
		if err := envInit(targets); err == nil {
			t.Errorf("-androidapi=%d: envInit succeeded, want an error", api)
		}
	}
	// The minimum itself is accepted.
	setAndroidAPIFlag(t, minAndroidAPI, true)
	if err := envInit(targets); err != nil {
		t.Errorf("-androidapi=%d: %v", minAndroidAPI, err)
	}
}

// ccFor returns the C compiler command that envInit set for the
// Android architecture arch.
func ccFor(arch string) string {
	return getenv(androidEnv[arch], "CC")
}

// TestEnvInitAndroidAPI checks the API level that a build targets with
// NDK r29, which supports levels 21 to 35: the lowest level of the NDK
// if -androidapi was not set, and the level of the flag otherwise.
// See golang/go#83044.
func TestEnvInitAndroidAPI(t *testing.T) {
	ndkRoot := t.TempDir()
	writeMockNDK(t, ndkRoot, "29.0.14206865", `{"min":21,"max":35}`, `{"armeabi-v7a": {}}`)
	t.Setenv("ANDROID_NDK_HOME", ndkRoot)
	restoreAndroidEnv(t)
	buildN = false

	testCases := []struct {
		set  bool // whether -androidapi was set
		flag int  // value of -androidapi
		want int
	}{
		{false, 0, 21},
		{true, 24, 24},
	}
	for _, tc := range testCases {
		setAndroidAPIFlag(t, tc.flag, tc.set)
		if err := envInit([]targetInfo{{"android", "arm"}}); err != nil {
			t.Fatal(err)
		}
		if androidNDKRoot != ndkRoot || androidNDKErr != nil {
			t.Errorf("selected NDK is (%q, %v), want (%q, nil)", androidNDKRoot, androidNDKErr, ndkRoot)
		}
		if buildAndroidAPI != tc.want {
			t.Errorf("API level is %d, want %d", buildAndroidAPI, tc.want)
		}
		if cc, want := ccFor("arm"), fmt.Sprintf("--target=armv7a-linux-androideabi%d", tc.want); !strings.HasSuffix(cc, want) {
			t.Errorf("CC for android/arm is %q, want it to end in %s", cc, want)
		}
	}
}

// TestEnvInitNDKForTargets checks that envInit selects the NDK for all the
// targets of the build before it takes the default API level from it.
func TestEnvInitNDKForTargets(t *testing.T) {
	// A newer NDK that has dropped both the old API levels and x86,
	// and an older one that still has them.
	home := t.TempDir()
	newerNDK := filepath.Join(home, "ndk", "newer")
	writeMockNDK(t, newerNDK, "27.0.0", `{"min":24,"max":35}`, `{"arm64-v8a": {}, "armeabi-v7a": {}, "x86_64": {}}`)
	olderNDK := filepath.Join(home, "ndk", "older")
	writeMockNDK(t, olderNDK, "23.0.0", `{"min":16,"max":23}`, `{"arm64-v8a": {}, "armeabi-v7a": {}, "x86": {}, "x86_64": {}}`)
	t.Setenv("ANDROID_HOME", home)
	t.Setenv("ANDROID_NDK_HOME", "")
	restoreAndroidEnv(t)
	buildN = false

	arm := targetInfo{"android", "arm"}
	x86 := targetInfo{"android", "386"}
	testCases := []struct {
		name    string
		set     bool // whether -androidapi was set
		flag    int  // value of -androidapi
		targets []targetInfo
		wantNDK string // "" if no NDK can be used
		wantAPI int
	}{
		{"default level, target that only the older NDK has", false, 0, []targetInfo{x86}, olderNDK, 16},
		{"default level, target that both NDKs have", false, 0, []targetInfo{arm}, newerNDK, 24},
		{"default level, both targets", false, 0, []targetInfo{arm, x86}, olderNDK, 16},
		{"default level, no targets", false, 0, nil, newerNDK, 24},
		{"level that only the older NDK has", true, 21, []targetInfo{arm}, olderNDK, 21},
		{"level and target that no NDK has together", true, 24, []targetInfo{x86}, "", 24},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			setAndroidAPIFlag(t, tc.flag, tc.set)
			if err := envInit(tc.targets); err != nil {
				t.Fatal(err)
			}
			if tc.wantNDK == "" {
				if androidNDKErr == nil {
					t.Errorf("selected NDK %q, want an error", androidNDKRoot)
				}
				return
			}
			if androidNDKRoot != tc.wantNDK || androidNDKErr != nil {
				t.Fatalf("selected NDK is (%q, %v), want (%q, nil)", androidNDKRoot, androidNDKErr, tc.wantNDK)
			}
			if buildAndroidAPI != tc.wantAPI {
				t.Errorf("API level is %d, want %d", buildAndroidAPI, tc.wantAPI)
			}
			// The compilers must come from the selected NDK and
			// target the level settled on.
			for _, target := range tc.targets {
				toolchain := ndk.Toolchain(target.arch)
				clang := toolchain.Path(tc.wantNDK, "clang")
				wantTarget := fmt.Sprintf("--target=%s%d", toolchain.clangPrefix, tc.wantAPI)
				if cc := ccFor(target.arch); !strings.HasPrefix(cc, clang+" ") || !strings.Contains(cc, wantTarget) {
					t.Errorf("CC for %s is %q, want %s with %s", target, cc, clang, wantTarget)
				}
			}
		})
	}
}
