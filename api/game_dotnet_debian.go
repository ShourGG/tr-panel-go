package api

import (
	"crypto/sha256"
	"fmt"
	"io"
	"net/http"
	"net/url"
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

func installDebianDotNetRuntime(runner *packageCommandRunner, action, runtimeVersion string) error {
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
	runner.report("正在准备 Debian 12 Microsoft .NET 软件源", setupProgress)
	manual := buildManualDotNetInstallCommand(runtimeVersion, debianDotNetRepo)
	packageFile, err := downloadDebianDotNetRepoPackageFile(runner.proxy)
	if err != nil {
		return fmt.Errorf("准备 Debian 12 .NET 软件源失败 | manual=%s: %w", manual, err)
	}
	defer os.Remove(packageFile)

	runStep := func(progress int, label, command string, args ...string) error {
		runner.report(label, progress)
		output, err := runner.run(progress, label, command, args...)
		if actionErr, ok := asPackageCommandActionError(err); ok {
			return actionErr
		}
		if err != nil {
			return fmt.Errorf("%s失败 | output=%s | manual=%s: %w", label, strings.TrimSpace(output), manual, err)
		}
		return nil
	}
	if err := runStep(setupProgress, "安装 Debian 12 Microsoft 软件源", "dpkg", "--force-confmiss", "-i", packageFile); err != nil {
		return err
	}
	runner.report("更新 Debian 软件包列表", runtimeProgress)
	updateWarning, updateOutput, err := runner.refreshDotNetPackageLists(runtimeProgress, "更新 Debian 软件包列表", dotNetAptSourcesForRepo(debianDotNetRepo))
	if actionErr, ok := asPackageCommandActionError(err); ok {
		return actionErr
	}
	if err != nil {
		return fmt.Errorf("更新 Debian 软件包列表失败（.NET 软件源无法更新，或软件源出现了其他错误） | output=%s | manual=%s: %w",
			strings.TrimSpace(updateOutput), manual, err)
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
		if _, ok := asPackageCommandActionError(err); ok || updateWarning == "" {
			return err
		}
		return fmt.Errorf("%w%s", err, dotNetAptUpdateWarningHint(updateWarning))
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
	runner.report(fmt.Sprintf(".NET %s 验证通过", runtimeVersion), progress)
	return nil
}

// downloadDebianDotNetRepoPackageFile is replaceable in tests, which must not
// download from packages.microsoft.com.
var downloadDebianDotNetRepoPackageFile = downloadDebianDotNetRepoPackage

func downloadDebianDotNetRepoPackage(proxy string) (string, error) {
	client := &http.Client{Timeout: 30 * time.Second}
	if proxy != "" {
		proxyURL, err := url.Parse(proxy)
		if err != nil {
			// url errors quote the input, which may contain a password.
			return "", fmt.Errorf("%s 格式无效", dotNetProxyEnv)
		}
		transport := http.DefaultTransport.(*http.Transport).Clone()
		transport.Proxy = http.ProxyURL(proxyURL)
		client.Transport = transport
	}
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
