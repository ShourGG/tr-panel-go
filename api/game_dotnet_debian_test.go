package api

import "testing"

func TestDotNetRepositoryMatchesSupportedDistro(t *testing.T) {
	for _, tc := range []struct {
		name string
		os   LinuxDistroInfo
		repo string
	}{
		{"debian-bookworm", LinuxDistroInfo{ID: "debian", VersionID: "12"}, debianDotNetRepo},
		{"debian-bullseye", LinuxDistroInfo{ID: "debian", VersionID: "11"}, ""},
		{"ubuntu-jammy", LinuxDistroInfo{ID: "ubuntu", VersionID: "22.04"}, "ppa:dotnet/backports"},
		{"ubuntu-noble", LinuxDistroInfo{ID: "ubuntu", VersionID: "24.04"}, "ppa:dotnet/backports"},
		{"alpine", LinuxDistroInfo{ID: "alpine", VersionID: "3.22"}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := dotNetRepoForDistro(tc.os)
			if got != tc.repo || (err != nil) != (tc.repo == "") {
				t.Fatalf("got repo %q and error %v, want %q", got, err, tc.repo)
			}
		})
	}
}

func TestDotNetRuntimeRequiresMatchingFrameworkAndVersion(t *testing.T) {
	otherRuntimes := "Microsoft.AspNetCore.App 8.0.16 [/usr/share/dotnet/shared/Microsoft.AspNetCore.App]\r\n" +
		"Microsoft.NETCore.App 8.01.2 [/usr/share/dotnet/shared/Microsoft.NETCore.App]\r\n" +
		"Microsoft.NETCore.App 9.0.23 [/usr/share/dotnet/shared/Microsoft.NETCore.App]\r\n"
	if hasDotNetRuntime(otherRuntimes, "8.0") {
		t.Fatal("other frameworks or version lines must not satisfy .NET 8.0")
	}
	matching := "Microsoft.NETCore.App 8.0.34 [/usr/share/dotnet/shared/Microsoft.NETCore.App]\r\n"
	if !hasDotNetRuntime(otherRuntimes+matching, "8.0") {
		t.Fatal("expected .NET 8.0.34 to satisfy .NET 8.0")
	}
}
