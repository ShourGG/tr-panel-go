package api

import (
	"crypto/sha256"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"
)

const (
	debianDotNetRepo           = "packages.microsoft.com (Debian 12)"
	debianDotNetRepoPackageURL = "https://packages.microsoft.com/config/debian/12/packages-microsoft-prod.deb"
	// Verify the repository bootstrap before passing it to the root package manager.
	debianDotNetRepoPackageSHA256 = "8434dcb8c346dc95fbd63dbece056c343704590b58b6a5c323d39acf52bf0b48"
)

func installDebianDotNetRuntime(gameType, action, runtimeVersion string) error {
	switch runtimeVersion {
	case "6.0", "8.0", "9.0":
	default:
		return fmt.Errorf("Debian 12 不支持自动安装 .NET %s", runtimeVersion)
	}

	repair := action == "repair"
	setupProgress, runtimeProgress := 91, 92
	if repair {
		setupProgress, runtimeProgress = 32, 72
	}
	sendProgress := func(gameType, message string, progress int) {
		sendGameRuntimeProgress(gameType, action, message, progress)
	}
	sendProgress(gameType, "正在准备 Debian 12 Microsoft .NET 软件源", setupProgress)
	manual := buildManualDotNetInstallCommand(runtimeVersion, debianDotNetRepo)
	packageFile, err := downloadDebianDotNetRepoPackage()
	if err != nil {
		return fmt.Errorf("准备 Debian 12 .NET 软件源失败 | manual=%s: %w", manual, err)
	}
	defer os.Remove(packageFile)

	runStep := func(progress int, label, command string, args ...string) error {
		sendProgress(gameType, label, progress)
		output, err := runPackageManagerCommandWithRetryForAction(gameType, action, progress, label, command, args...)
		if err != nil {
			return fmt.Errorf("%s失败 | output=%s | manual=%s: %w", label, strings.TrimSpace(output), manual, err)
		}
		return nil
	}
	if err := runStep(setupProgress, "安装 Debian 12 Microsoft 软件源", "dpkg", "--force-confmiss", "-i", packageFile); err != nil {
		return err
	}
	if err := runStep(runtimeProgress, "更新 Debian 软件包列表", "apt-get", "update", "-qq", "-o", "APT::Update::Error-Mode=any"); err != nil {
		return err
	}
	args := []string{"install", "-y", "--no-remove"}
	if repair {
		args = append(args, "--reinstall", "dotnet-hostfxr-"+runtimeVersion)
		if _, _, err := checkSpecificDotNetRuntime(runtimeVersion); err != nil {
			// The shared launcher can also be missing from an otherwise installed package.
			args = append(args, "dotnet-host")
		}
	}
	if err := runStep(runtimeProgress, "安装 .NET "+runtimeVersion+" Runtime", "apt-get", append(args, "dotnet-runtime-"+runtimeVersion)...); err != nil {
		return err
	}

	ready, output, err := checkSpecificDotNetRuntime(runtimeVersion)
	if err != nil {
		return fmt.Errorf("验证 Debian 12 .NET %s 运行时失败 | output=%s | manual=%s: %w", runtimeVersion, strings.TrimSpace(output), manual, err)
	}
	if !ready {
		return fmt.Errorf("当前 PATH 中的 dotnet 仍未识别 .NET %s | output=%s | manual=%s", runtimeVersion, strings.TrimSpace(output), manual)
	}
	progress := 93
	if repair {
		progress = 100
	}
	sendProgress(gameType, fmt.Sprintf(".NET %s 验证通过", runtimeVersion), progress)
	return nil
}

func downloadDebianDotNetRepoPackage() (string, error) {
	client := &http.Client{Timeout: 30 * time.Second}
	res, err := client.Get(debianDotNetRepoPackageURL)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return "", fmt.Errorf("Microsoft 软件源包 HTTP %d", res.StatusCode)
	}
	f, err := os.CreateTemp("", "tr-panel-debian-dotnet-*.deb")
	if err != nil {
		return "", err
	}
	hash := sha256.New()
	const maxPackageSize = 1024 * 1024
	n, copyErr := io.Copy(io.MultiWriter(f, hash), io.LimitReader(res.Body, maxPackageSize+1))
	closeErr := f.Close()
	if copyErr != nil || closeErr != nil || n > maxPackageSize || fmt.Sprintf("%x", hash.Sum(nil)) != debianDotNetRepoPackageSHA256 {
		os.Remove(f.Name())
		if copyErr != nil {
			return "", copyErr
		}
		if closeErr != nil {
			return "", closeErr
		}
		return "", fmt.Errorf("Microsoft 软件源包 SHA-256 校验失败")
	}
	return f.Name(), nil
}
