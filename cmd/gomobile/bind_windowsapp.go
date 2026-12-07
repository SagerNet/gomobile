// Copyright 2026 The Go Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package main

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"text/template"
	"unicode"
	"unicode/utf8"

	"golang.org/x/sync/errgroup"
	"golang.org/x/tools/go/packages"

	"github.com/sagernet/gomobile/bind"
)

func goWindowsBind(libName string, gobind string, pkgs []*packages.Package, targets []targetInfo) error {
	firstRune, size := utf8.DecodeRuneInString(pkgs[0].Name)
	title := string(unicode.ToUpper(firstRune)) + pkgs[0].Name[size:]
	if buildO == "" {
		buildO = title + "-windows"
	}
	nupkg := strings.HasSuffix(buildO, ".nupkg")
	if bindVersion != "" && !nupkg {
		return fmt.Errorf("-version is supported only with a .nupkg output")
	}
	if nupkg && !buildN {
		if _, err := exec.LookPath("dotnet"); err != nil {
			return fmt.Errorf("dotnet was not found in PATH: %w", err)
		}
	}
	if libName == "" {
		libName = bind.DefaultFlatLibName(pkgs[0].Name)
	}
	libName = strings.TrimSuffix(libName, ".dll")

	envs := make(map[string][]string, len(targets))
	for _, t := range targets {
		env, err := windowsEnvForArch(t.arch)
		if err != nil {
			return err
		}
		envs[t.arch] = env
	}

	cmd := exec.Command(
		gobind,
		"-lang=go,csharp",
		"-outdir="+tmpdir,
		"-libname="+libName,
	)
	cmd.Env = append(cmd.Env, envs[targets[0].arch]...)
	tags := append(buildTags[:], buildTagsNotMacos...)
	if len(tags) > 0 {
		cmd.Args = append(cmd.Args, "-tags="+strings.Join(tags, ","))
	}
	if bindNamespace != "" {
		cmd.Args = append(cmd.Args, "-namespace="+bindNamespace)
	}
	for _, p := range pkgs {
		cmd.Args = append(cmd.Args, p.PkgPath)
	}
	if err := runCmd(cmd); err != nil {
		return err
	}

	modulesUsed, err := areGoModulesUsed()
	if err != nil {
		return err
	}
	var buildRoot string
	if modulesUsed {
		buildRoot, err = filepath.Abs(filepath.Join(".", "build"))
		if err != nil {
			return err
		}
		if !buildN {
			if err := os.MkdirAll(buildRoot, 0755); err != nil {
				return err
			}
			defer os.Remove(buildRoot)
		}
	}

	dlls := make(map[string]string, len(targets))
	var wg errgroup.Group
	for _, t := range targets {
		dll := filepath.Join(tmpdir, "windows-"+t.arch, libName+".dll")
		dlls[windowsRuntimeIdentifier(t.arch)] = dll
		wg.Go(func() error {
			return buildWindowsDLL(libName, dll, t.arch, envs[t.arch], modulesUsed, buildRoot)
		})
	}
	if err := wg.Wait(); err != nil {
		return err
	}

	if nupkg {
		return packWindowsNuGet(libName, dlls)
	}
	return writeWindowsDirectory(pkgs[0].Name, title, libName, dlls)
}

func buildWindowsDLL(libName string, dll string, arch string, env []string, modulesUsed bool, buildRoot string) error {
	env = append(env[:len(env):len(env)], fmt.Sprintf("GOPATH=%s%c%s", tmpdir, filepath.ListSeparator, goEnv("GOPATH")))

	srcDir := filepath.Join(tmpdir, "src", "gobind")
	if modulesUsed {
		archBuildDir := filepath.Join(buildRoot, "windows-"+arch)
		newSrcDir := filepath.Join(archBuildDir, libName)
		if !buildN {
			if err := os.RemoveAll(archBuildDir); err != nil {
				return err
			}
			defer os.RemoveAll(archBuildDir)
			if err := doCopyAll(newSrcDir, srcDir); err != nil {
				return err
			}
		}
		srcDir = newSrcDir
	}

	return goBuildAt(srcDir, ".", env, "-buildmode=c-shared", "-o="+dll)
}

func windowsRuntimeIdentifier(arch string) string {
	switch arch {
	case "amd64":
		return "win-x64"
	case "arm64":
		return "win-arm64"
	default:
		panic("unsupported windows arch: " + arch)
	}
}

func writeWindowsDirectory(pkgName, title, libName string, dlls map[string]string) error {
	if err := removeAll(buildO); err != nil {
		return err
	}
	if err := mkdir(buildO); err != nil {
		return err
	}
	if !buildN {
		if err := doCopyAll(buildO, filepath.Join(tmpdir, "csharp")); err != nil {
			return err
		}
	}
	for rid, dll := range dlls {
		if err := copyFile(filepath.Join(buildO, "runtimes", rid, "native", libName+".dll"), dll); err != nil {
			return err
		}
	}
	data := struct {
		ID          string
		PackageName string
		LibName     string
	}{
		ID:          msbuildIdentifier(title),
		PackageName: pkgName,
		LibName:     libName,
	}
	return writeFile(filepath.Join(buildO, title+".props"), func(w io.Writer) error {
		return windowsPropsTmpl.Execute(w, data)
	})
}

func packWindowsNuGet(libName string, dlls map[string]string) error {
	base := filepath.Base(buildO)
	packageID := strings.TrimSuffix(base, ".nupkg")
	assemblyName := packageID
	if ns := strings.TrimSuffix(strings.TrimSpace(bindNamespace), "."); ns != "" {
		assemblyName = ns + "." + packageID
	} else if strings.EqualFold(libName, assemblyName) {
		assemblyName = "Go." + packageID
	}
	if strings.EqualFold(libName, assemblyName) {
		return fmt.Errorf("native library name %q collides with managed assembly %q", libName+".dll", assemblyName+".dll")
	}
	version := bindVersion
	if version == "" {
		version = "1.0.0"
	}

	csharpDir := filepath.Join(tmpdir, "csharp")
	csproj := filepath.Join(csharpDir, packageID+".csproj")
	data := struct {
		AssemblyName string
		PackageID    string
		Version      string
		LibName      string
		DLLs         map[string]string
	}{
		AssemblyName: assemblyName,
		PackageID:    packageID,
		Version:      version,
		LibName:      libName,
		DLLs:         dlls,
	}
	if err := writeFile(csproj, func(w io.Writer) error {
		return windowsCsprojTmpl.Execute(w, data)
	}); err != nil {
		return err
	}

	packDir := filepath.Join(tmpdir, "pack")
	pack := exec.Command("dotnet", "pack", csproj, "-c", "Release", "-o", packDir)
	pack.Dir = csharpDir
	if err := runCmd(pack); err != nil {
		return err
	}
	if buildN {
		return nil
	}
	nupkgs, err := filepath.Glob(filepath.Join(packDir, "*.nupkg"))
	if err != nil {
		return err
	}
	if len(nupkgs) != 1 {
		return fmt.Errorf("dotnet pack produced %d packages in %s", len(nupkgs), packDir)
	}
	return copyFile(buildO, nupkgs[0])
}

func msbuildIdentifier(s string) string {
	var b strings.Builder
	for i, r := range s {
		if r < utf8.RuneSelf && (unicode.IsLetter(r) || r == '_' || i > 0 && unicode.IsDigit(r)) {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	return b.String()
}

var windowsCsprojTmpl = template.Must(template.New("csproj").Parse(`<Project Sdk="Microsoft.NET.Sdk">
  <PropertyGroup>
    <TargetFramework>net8.0</TargetFramework>
    <AssemblyName>{{.AssemblyName | html}}</AssemblyName>
    <PackageId>{{.PackageID | html}}</PackageId>
    <Version>{{.Version | html}}</Version>
    <AllowUnsafeBlocks>true</AllowUnsafeBlocks>
    <IsAotCompatible>true</IsAotCompatible>
    <Nullable>disable</Nullable>
    <ImplicitUsings>disable</ImplicitUsings>
    <GenerateDocumentationFile>true</GenerateDocumentationFile>
    <NoWarn>$(NoWarn);CS1591</NoWarn>
  </PropertyGroup>
  <ItemGroup>
{{- range $rid, $dll := .DLLs}}
    <None Include="{{$dll | html}}" Pack="true" PackagePath="runtimes/{{$rid}}/native/{{$.LibName | html}}.dll" />
{{- end}}
  </ItemGroup>
</Project>
`))

var windowsPropsTmpl = template.Must(template.New("props").Parse(`<Project>
  <PropertyGroup>
    <AllowUnsafeBlocks>true</AllowUnsafeBlocks>
  </PropertyGroup>
  <ItemGroup>
    <Compile Include="$(MSBuildThisFileDirectory)*.cs" />
  </ItemGroup>
  <Target Name="_Gobind{{.ID}}Native" BeforeTargets="AssignTargetPaths;GetCopyToOutputDirectoryItems">
    <PropertyGroup>
      <_Gobind{{.ID}}Rid Condition="'$(RuntimeIdentifier)' != '' and $(RuntimeIdentifier.Contains('arm64'))">win-arm64</_Gobind{{.ID}}Rid>
      <_Gobind{{.ID}}Rid Condition="'$(_Gobind{{.ID}}Rid)' == '' and '$(RuntimeIdentifier)' != '' and ($(RuntimeIdentifier.Contains('x64')) or $(RuntimeIdentifier.Contains('amd64')))">win-x64</_Gobind{{.ID}}Rid>
      <_Gobind{{.ID}}Rid Condition="'$(_Gobind{{.ID}}Rid)' == '' and '$(PlatformTarget)' == 'ARM64'">win-arm64</_Gobind{{.ID}}Rid>
      <_Gobind{{.ID}}Rid Condition="'$(_Gobind{{.ID}}Rid)' == '' and '$(PlatformTarget)' == 'x64'">win-x64</_Gobind{{.ID}}Rid>
      <_Gobind{{.ID}}Rid Condition="'$(_Gobind{{.ID}}Rid)' == '' and '$(Platform)' == 'ARM64'">win-arm64</_Gobind{{.ID}}Rid>
      <_Gobind{{.ID}}Rid Condition="'$(_Gobind{{.ID}}Rid)' == '' and '$(Platform)' == 'x64'">win-x64</_Gobind{{.ID}}Rid>
      <_Gobind{{.ID}}Rid Condition="'$(_Gobind{{.ID}}Rid)' == '' and (('$(NETCoreSdkRuntimeIdentifier)' != '' and $(NETCoreSdkRuntimeIdentifier.Contains('arm64'))) or '$(PROCESSOR_ARCHITECTURE)' == 'ARM64')">win-arm64</_Gobind{{.ID}}Rid>
      <_Gobind{{.ID}}Rid Condition="'$(_Gobind{{.ID}}Rid)' == ''">win-x64</_Gobind{{.ID}}Rid>
      <_Gobind{{.ID}}Dll>$(MSBuildThisFileDirectory)runtimes\$(_Gobind{{.ID}}Rid)\native\{{.LibName | html}}.dll</_Gobind{{.ID}}Dll>
    </PropertyGroup>
    <Error Condition="!Exists('$(_Gobind{{.ID}}Dll)')" Text="$(_Gobind{{.ID}}Dll) does not exist; bind {{.PackageName | html}} for $(_Gobind{{.ID}}Rid)." />
    <ItemGroup>
      <ContentWithTargetPath Include="$(_Gobind{{.ID}}Dll)" TargetPath="{{.LibName | html}}.dll" CopyToOutputDirectory="PreserveNewest" CopyToPublishDirectory="PreserveNewest" />
    </ItemGroup>
  </Target>
</Project>
`))
