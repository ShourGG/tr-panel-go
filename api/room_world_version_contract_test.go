package api

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"

	"terraria-panel/config"
	"terraria-panel/models"
)

// fakeWorldHeader is the start of a .wld file: release, the "relogic" magic,
// FileType.World, revision and favorite flags.
func fakeWorldHeader(release int32) []byte {
	var header bytes.Buffer
	_ = binary.Write(&header, binary.LittleEndian, release)
	header.WriteString("relogic")
	header.WriteByte(terrariaFileTypeWorld)
	_ = binary.Write(&header, binary.LittleEndian, uint32(7))
	_ = binary.Write(&header, binary.LittleEndian, uint64(0))
	header.WriteString("world body")
	return header.Bytes()
}

// usLiteral encodes a #US heap entry: length byte, UTF-16LE text, terminal flag.
func usLiteral(text string) []byte {
	encoded := []byte{byte(2*len(text) + 1)}
	for _, char := range text {
		encoded = append(encoded, byte(char), 0)
	}
	return append(encoded, 0)
}

func fakeTerrariaAssembly(versions ...string) string {
	var assembly bytes.Buffer
	assembly.WriteString("MZ fake assembly\x00")
	assembly.Write(usLiteral("Terraria Server "))
	for _, version := range versions {
		assembly.Write(usLiteral("v" + version))
	}
	assembly.WriteString("\x00trailer")
	return assembly.String()
}

func TestReadTerrariaWorldRelease(t *testing.T) {
	dir := t.TempDir()
	write := func(name string, content []byte) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, content, 0644); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
		return path
	}
	for _, release := range []int32{279, 326} {
		if got, err := readTerrariaWorldRelease(write("w"+strconv.Itoa(int(release))+".wld", fakeWorldHeader(release))); err != nil || got != int(release) {
			t.Fatalf("release %d header read as %d, err=%v", release, got, err)
		}
	}
	// Worlds older than release 135 have no metadata block.
	legacy := make([]byte, 4)
	binary.LittleEndian.PutUint32(legacy, 102)
	if got, err := readTerrariaWorldRelease(write("legacy.wld", legacy)); err != nil || got != 102 {
		t.Fatalf("legacy header read as %d, err=%v", got, err)
	}

	badMagic := fakeWorldHeader(279)
	copy(badMagic[4:11], "notrelo")
	wrongType := fakeWorldHeader(279)
	wrongType[11] = 3 // FileType.Player
	negative := fakeWorldHeader(279)
	binary.LittleEndian.PutUint32(negative[:4], uint32(0xFFFFFFFF))
	for name, content := range map[string][]byte{
		"empty":         {},
		"truncated":     {0x17, 0x01},
		"no-signature":  fakeWorldHeader(279)[:4],
		"bad-magic":     badMagic,
		"player-file":   wrongType,
		"negative":      negative,
		"huge-release":  fakeWorldHeader(1 << 20),
		"html-download": []byte("<!DOCTYPE html><html>"),
	} {
		if got, err := readTerrariaWorldRelease(write(name+".wld", content)); err == nil {
			t.Fatalf("%s was accepted as a world header with release %d", name, got)
		}
	}
}

func TestReadAssemblyTerrariaVersion(t *testing.T) {
	dir := t.TempDir()
	read := func(name string, content []byte) (string, error) {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, content, 0644); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
		return readAssemblyTerrariaVersion(path)
	}

	if got, err := read("single.dll", []byte(fakeTerrariaAssembly("1.4.5.8"))); err != nil || got != "1.4.5.8" {
		t.Fatalf("single literal = %q, err=%v", got, err)
	}
	if got, err := read("repeated.dll", []byte(fakeTerrariaAssembly("1.4.4.9", "1.4.4.9"))); err != nil || got != "1.4.4.9" {
		t.Fatalf("repeated literal = %q, err=%v", got, err)
	}
	if got, err := read("five-part.dll", []byte(fakeTerrariaAssembly("1.4.4.8.1"))); err != nil || got != "1.4.4.8.1" {
		t.Fatalf("five-part literal = %q, err=%v", got, err)
	}
	// A literal split across the scanner's chunk boundary is still found.
	for _, offset := range []int{assemblyScanChunk - 9, assemblyScanChunk - 1, assemblyScanChunk, 2*assemblyScanChunk - 4} {
		content := bytes.Repeat([]byte{0xCC}, offset)
		content = append(content, usLiteral("v1.4.6.2")...)
		content = append(content, bytes.Repeat([]byte{0xCC}, 32)...)
		if got, err := read("boundary-"+strconv.Itoa(offset)+".dll", content); err != nil || got != "1.4.6.2" {
			t.Fatalf("literal at offset %d = %q, err=%v", offset, got, err)
		}
	}

	embedded := []byte("MZ")
	embedded = append(embedded, usLiteral("Terraria v1.4.4.9 server")...)
	for name, content := range map[string][]byte{
		"none":           []byte("MZ no version here"),
		"ambiguous":      []byte(fakeTerrariaAssembly("1.4.4.9", "1.4.5.8")),
		"embedded only":  embedded,
		"plain text":     []byte("v1.4.4.9"),
		"utf16 unframed": []byte("MZ\x00v\x001\x00.\x004\x00.\x004\x00.\x009\x00"),
	} {
		if got, err := read(strings.ReplaceAll(name, " ", "-")+".dll", content); err == nil {
			t.Fatalf("%s: detected version %q, want undetermined", name, got)
		}
	}
}

func TestTerrariaWorldReleaseTable(t *testing.T) {
	for version, want := range map[string]int{"1.4.4.9": 279, "1.4.5.6": 319, "1.4.5.8": 326, "1.4.6.2": 329} {
		if got := terrariaWorldReleases[version]; got != want {
			t.Fatalf("release of %s = %d, want %d", version, got, want)
		}
	}
	versions := make([]string, 0, len(terrariaWorldReleases))
	for version := range terrariaWorldReleases {
		if !terrariaVersionPattern.MatchString(version) {
			t.Fatalf("table version %q does not match the detector's version pattern", version)
		}
		versions = append(versions, version)
	}
	sort.Slice(versions, func(i, j int) bool { return compareVersionStrings(versions[i], versions[j]) < 0 })
	for index := 1; index < len(versions); index++ {
		if terrariaWorldReleases[versions[index]] < terrariaWorldReleases[versions[index-1]] {
			t.Fatalf("release table is not monotonic: %s=%d after %s=%d", versions[index], terrariaWorldReleases[versions[index]],
				versions[index-1], terrariaWorldReleases[versions[index-1]])
		}
	}
}

type worldVersionConflictBody struct {
	Success               *bool  `json:"success"`
	Code                  string `json:"code"`
	Message               string `json:"message"`
	WorldRelease          int    `json:"worldRelease"`
	ServerRelease         int    `json:"serverRelease"`
	ServerTerrariaVersion string `json:"serverTerrariaVersion"`
}

func assertWorldVersionConflict(t *testing.T, fixture *roomDeletionAPIFixture, capture *tModLoaderLaunchCapture, targetWorld string, worldRelease int, serverVersion string, serverRelease int) {
	t.Helper()
	response := fixture.start()
	var body worldVersionConflictBody
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode START response %q: %v", response.Body.String(), err)
	}
	if response.Code != http.StatusConflict || body.Success == nil || *body.Success || body.Code != "WORLD_VERSION_TOO_NEW" ||
		body.WorldRelease != worldRelease || body.ServerRelease != serverRelease || body.ServerTerrariaVersion != serverVersion {
		t.Fatalf("START status=%d body=%s, want 409 WORLD_VERSION_TOO_NEW world=%d server=%s/%d",
			response.Code, response.Body.String(), worldRelease, serverVersion, serverRelease)
	}
	if !strings.Contains(body.Message, "无法加载") || !strings.Contains(body.Message, serverVersion) {
		t.Fatalf("conflict message %q does not explain the version mismatch", body.Message)
	}
	if capture.calls != 0 {
		t.Fatalf("START launched a server for a world it cannot load: calls=%d", capture.calls)
	}
	if _, err := os.Stat(targetWorld); !os.IsNotExist(err) {
		t.Fatalf("too-new world was copied into the room: stat err=%v", err)
	}
	room, err := fixture.store.GetByID(fixture.room.ID)
	if err != nil || room == nil || room.Status != "stopped" || room.PID != 0 {
		t.Fatalf("refused START changed room runtime state: room=%#v err=%v", room, err)
	}
}

func TestStartRefusesToCopyWorldNewerThanServer(t *testing.T) {
	t.Run("vanilla", func(t *testing.T) {
		for _, tc := range []struct {
			name        string
			assembly    string
			marker      string
			release     int32
			wantVersion string
			wantRelease int
		}{
			{name: "assembly 1.4.4.9 vs 1.4.5 world", assembly: fakeTerrariaAssembly("1.4.4.9"), release: 315, wantVersion: "1.4.4.9", wantRelease: 279},
			{name: "marker fallback", assembly: "not an assembly", marker: "1.4.5.8\n", release: 329, wantVersion: "1.4.5.8", wantRelease: 326},
		} {
			t.Run(tc.name, func(t *testing.T) {
				fixture := newRoomStartFixture(t, "vanilla", func(*models.Room) {})
				setFixtureRoomWorldSource(t, fixture, "existing")
				writeRoomGameFixtureFile(t, "vanilla/TerrariaServer.exe", tc.assembly)
				if tc.marker != "" {
					writeRoomGameFixtureFile(t, "vanilla/.installed_version", tc.marker)
				}
				writeWorldSourceFixtureFile(t, filepath.Join(config.SharedWorldsDir, fixture.room.WorldFile), string(fakeWorldHeader(tc.release)))
				capture := installTModLoaderLaunchCapture(t)

				assertWorldVersionConflict(t, fixture, capture, filepath.Join(fixture.roomDir, fixture.room.WorldFile), int(tc.release), tc.wantVersion, tc.wantRelease)
			})
		}
	})

	t.Run("tshock", func(t *testing.T) {
		for _, tc := range []struct {
			name        string
			roomCopy    string
			release     int32
			wantVersion string
			wantRelease int
		}{
			{name: "shared package 1.4.5.8 vs 1.4.6 world", release: 329, wantVersion: "1.4.5.8", wantRelease: 326},
			// A started room runs its own TShock copy, which may be older.
			{name: "room copy 1.4.4.9 vs 1.4.5.8 world", roomCopy: "1.4.4.9", release: 326, wantVersion: "1.4.4.9", wantRelease: 279},
		} {
			t.Run(tc.name, func(t *testing.T) {
				fixture := newRoomStartFixture(t, "tshock", func(*models.Room) {})
				writeRoomGameFixtureFile(t, "tshock/bin/OTAPI.dll", fakeTerrariaAssembly("1.4.5.8"))
				if tc.roomCopy != "" {
					writeWorldSourceFixtureFile(t, filepath.Join(fixture.roomDir, "tshock", "bin", "OTAPI.dll"), fakeTerrariaAssembly(tc.roomCopy))
				}
				writeWorldSourceFixtureFile(t, filepath.Join(config.DataDir, "rooms", "room-9999", fixture.room.WorldFile), string(fakeWorldHeader(tc.release)))
				capture := installTModLoaderLaunchCapture(t)

				assertWorldVersionConflict(t, fixture, capture, filepath.Join(fixture.roomDir, fixture.room.WorldFile), int(tc.release), tc.wantVersion, tc.wantRelease)
			})
		}
	})

	t.Run("tmodloader", func(t *testing.T) {
		fixture := newTModLoaderConfigFixture(t, func(*models.Room) {})
		writeRoomGameFixtureFile(t, "tModLoader/tModLoader.dll", fakeTerrariaAssembly("1.4.4.9"))
		writeWorldSourceFixtureFile(t, filepath.Join(config.SharedWorldsDir, tModLoaderConfigContractWorld+".wld"), string(fakeWorldHeader(315)))
		writeWorldSourceFixtureFile(t, filepath.Join(config.SharedWorldsDir, tModLoaderConfigContractWorld+".twld"), "mod data")
		capture := installTModLoaderLaunchCapture(t)

		assertWorldVersionConflict(t, fixture, capture, fixture.tModLoaderWorldPath(), 315, "1.4.4.9", 279)
		if _, err := os.Stat(strings.TrimSuffix(fixture.tModLoaderWorldPath(), ".wld") + ".twld"); !os.IsNotExist(err) {
			t.Fatalf("refused tModLoader copy left a sidecar behind: stat err=%v", err)
		}
	})
}

func TestStartCopiesWorldTheServerCanLoad(t *testing.T) {
	for _, tc := range []struct {
		name     string
		assembly string
		release  int32
	}{
		{name: "same release", assembly: fakeTerrariaAssembly("1.4.5.8"), release: 326},
		{name: "older world", assembly: fakeTerrariaAssembly("1.4.6.2"), release: 279},
		// Without a reliable server version the copy is not blocked.
		{name: "unknown server version", assembly: "not an assembly", release: 999},
		{name: "server newer than the release table", assembly: fakeTerrariaAssembly("1.4.9.9"), release: 999},
		{name: "unreadable world header", assembly: fakeTerrariaAssembly("1.4.4.9"), release: -1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fixture := newRoomStartFixture(t, "vanilla", func(*models.Room) {})
			writeRoomGameFixtureFile(t, "vanilla/TerrariaServer.exe", tc.assembly)
			world := fakeWorldHeader(tc.release)
			if tc.release < 0 {
				world = []byte("not a world")
			}
			writeWorldSourceFixtureFile(t, filepath.Join(config.SharedWorldsDir, fixture.room.WorldFile), string(world))
			capture := installTModLoaderLaunchCapture(t)

			startRoomToLaunch(t, fixture, capture)
			copied, err := os.ReadFile(filepath.Join(fixture.roomDir, fixture.room.WorldFile))
			if err != nil || !bytes.Equal(copied, world) {
				t.Fatalf("world was not copied: content=%q err=%v", copied, err)
			}
			if values := readRoomServerConfig(t, roomVanillaConfigPath(fixture.room.ID)); values["autocreate"] != "0" {
				t.Fatalf("copied world autocreate=%q, want 0", values["autocreate"])
			}
		})
	}
}

// The calibration against real server binaries is documented here so a future
// table update can be re-verified the same way: each assembly holds exactly
// one Main.versionNumber literal.
func TestDetectRoomServerWorldSupportPerServerType(t *testing.T) {
	cleanup := setupRoomWorldFileTest(t)
	defer cleanup()
	isolateRoomGameServers(t)
	roomDir := filepath.Join(config.DataDir, "rooms", "room-1")

	if _, ok := detectRoomServerWorldSupport("vanilla", roomDir); ok {
		t.Fatal("vanilla support detected without an installed server")
	}
	writeRoomVanillaCore(t)
	writeRoomGameFixtureFile(t, "vanilla/TerrariaServer.exe", fakeTerrariaAssembly("1.4.6.2"))
	writeRoomGameFixtureFile(t, "tshock/bin/OTAPI.dll", fakeTerrariaAssembly("1.4.5.8"))
	writeRoomGameFixtureFile(t, "tModLoader/tModLoader.dll", fakeTerrariaAssembly("1.4.4.9"))
	for serverType, want := range map[string]roomServerWorldSupport{
		"vanilla":    {TerrariaVersion: "1.4.6.2", Release: 329, Source: filepath.Join(config.ServersDir, "vanilla", "TerrariaServer.exe")},
		"tshock":     {TerrariaVersion: "1.4.5.8", Release: 326, Source: filepath.Join(config.ServersDir, "tshock", "bin", "OTAPI.dll")},
		"tmodloader": {TerrariaVersion: "1.4.4.9", Release: 279, Source: filepath.Join(config.ServersDir, "tModLoader", "tModLoader.dll")},
	} {
		if got, ok := detectRoomServerWorldSupport(serverType, roomDir); !ok || got != want {
			t.Fatalf("%s support = %#v (ok=%v), want %#v", serverType, got, ok, want)
		}
	}
	if _, ok := detectRoomServerWorldSupport("unknown", roomDir); ok {
		t.Fatal("support detected for an unknown server type")
	}
}
