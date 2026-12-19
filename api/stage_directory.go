package api

import "os"

// publishedDirectoryMode is the mode of the directories the panel creates
// for servers, rooms and tools (config.EnsureDirs, room create and start,
// the SteamCMD parent): 0755.
const publishedDirectoryMode os.FileMode = 0755

// chmodStageDirectory is replaceable in tests, which check the mode on
// Windows too.
var chmodStageDirectory = os.Chmod

// createStageDirectory creates a staging directory in parentDir whose
// complete contents are later renamed onto a published directory, and gives
// it mode less the process umask, the mode os.MkdirAll(dir, mode) gives
// every other panel directory. os.MkdirTemp creates it with 0700, and up to
// v1.5.5 that mode replaced the published directory's own: servers/tshock
// after an install, update or keep-data uninstall, a room directory after a
// backup restore and data/steamcmd after a SteamCMD install. os.Chmod does
// not apply the umask itself, so without it a service hardened with
// UMask=0077 got world-readable 0755 directories there. If the mode cannot
// be set, the staging directory is removed and nothing is published.
func createStageDirectory(parentDir, pattern string, mode os.FileMode) (string, error) {
	stageDir, err := os.MkdirTemp(parentDir, pattern)
	if err != nil {
		return "", err
	}
	if err := chmodStageDirectory(stageDir, mode&^processUmask); err != nil {
		_ = os.RemoveAll(stageDir)
		return "", err
	}
	return stageDir, nil
}
