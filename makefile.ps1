param(
    [Parameter(Position = 0)]
    [string]$Command = "help"
)

$ErrorActionPreference = "Stop"
$NAME = "smee"
$OWNER = "byuoitav"
$DOCKER_URL = "ghcr.io"
$DOCKER_PKG = "$DOCKER_URL/$OWNER/$NAME"
$BUILD_DIR = "dist"
$BIN_NAME = "$NAME-linux-amd64"
$PRD_TAG_REGEX = '^v[0-9]+\.[0-9]+\.[0-9]+$'
$DEV_TAG_REGEX = '^v[0-9]+\.[0-9]+\.[0-9]+-.+$'

function Invoke-Checked {
    param([string]$Program, [string[]]$Arguments)
    & $Program @Arguments
    if ($LASTEXITCODE -ne 0) {
        throw "$Program failed with exit code $LASTEXITCODE"
    }
}

function Get-ImageTag {
    $script:COMMIT_HASH = (git rev-parse --short HEAD).Trim()
    if ($LASTEXITCODE -ne 0) { throw "Unable to read the current Git commit." }

    [string]$tag = git describe --exact-match --tags HEAD 2>$null
    $tag = $tag.Trim()
    if ($LASTEXITCODE -eq 0 -and $tag) { return $tag }
    return $script:COMMIT_HASH
}

$TAG = Get-ImageTag
Write-Host "The TAG is: $TAG"

function Deps {
	if (-not (Test-Path -LiteralPath "vendor/modules.txt")) {
		throw "Checked-in Go dependencies are missing. Restore vendor/modules.txt or run 'go mod vendor' to refresh vendor/."
	}
	Write-Host "Using checked-in Go dependencies from vendor/."
}

function Generate-Proto {
	if (-not (Get-Command "protoc" -ErrorAction SilentlyContinue)) {
		throw "protoc is required to regenerate the Go protobuf package. Install protoc and add it to PATH, then rerun this target."
	}

	Write-Host "Installing pinned Go protobuf generators..."
	Invoke-Checked "go" @("install", "google.golang.org/protobuf/cmd/protoc-gen-go@v1.27.1")
	Invoke-Checked "go" @("install", "google.golang.org/grpc/cmd/protoc-gen-go-grpc@v1.2.0")

	$goBin = (& go env GOBIN).Trim()
	if (-not $goBin) {
		$goBin = Join-Path ((& go env GOPATH).Trim()) "bin"
	}
	$oldPath = $env:PATH
	$env:PATH = "$goBin;$oldPath"
	try {
		Invoke-Checked "go" @("generate", "./cmd/alertmanager/deps.go")
	}
	finally {
		$env:PATH = $oldPath
	}
}

function Build {
    if (Test-Path -LiteralPath $BUILD_DIR) {
        Remove-Item -LiteralPath $BUILD_DIR -Recurse -Force
    }
    New-Item -Path $BUILD_DIR -ItemType Directory -Force | Out-Null

    $oldGoos = $env:GOOS
    $oldGoarch = $env:GOARCH
    $oldCgo = $env:CGO_ENABLED
    try {
        $env:GOOS = "linux"
        $env:GOARCH = "amd64"
        $env:CGO_ENABLED = "0"
        Invoke-Checked "go" @("build", "-v", "-o", "$BUILD_DIR/$BIN_NAME", "./cmd/alertmanager")
    }
    finally {
        $env:GOOS = $oldGoos
        $env:GOARCH = $oldGoarch
        $env:CGO_ENABLED = $oldCgo
    }

    New-Item -Path "$BUILD_DIR/website" -ItemType Directory -Force | Out-Null
    Copy-Item -Path @("website-vanilla/index.html", "website-vanilla/app.css", "website-vanilla/app.js", "website-vanilla/favicon.ico") -Destination "$BUILD_DIR/website" -Force
    Write-Host "Build output is located in ./$BUILD_DIR/."
}

function Clean {
    if (Test-Path -LiteralPath $BUILD_DIR) {
        Remove-Item -LiteralPath $BUILD_DIR -Recurse -Force
    }
    Invoke-Checked "go" @("clean")
}

function Get-ImageName {
    if ($TAG -eq $COMMIT_HASH -or $TAG -match $DEV_TAG_REGEX) {
        return "$DOCKER_PKG/${NAME}-dev:$TAG"
    }
    if ($TAG -match $PRD_TAG_REGEX) {
        return "$DOCKER_PKG/${NAME}:$TAG"
    }
    throw "Tag '$TAG' does not match a supported version format (vX.Y.Z or vX.Y.Z-suffix)."
}

function Image {
    Deps
    Build
    $imageName = Get-ImageName
    Invoke-Checked "docker" @("build", "-f", "dockerfile", "--build-arg", "NAME=$BIN_NAME", "-t", $imageName, $BUILD_DIR)
    Write-Host "Built image: $imageName"
}

function Deploy {
    Image
    if (-not $env:DOCKER_USERNAME -or -not $env:DOCKER_PASSWORD) {
        throw "Set DOCKER_USERNAME and DOCKER_PASSWORD before deploying. DOCKER_PASSWORD must be a GitHub classic personal access token with write:packages access to the Smee container package."
    }
    $env:DOCKER_PASSWORD | docker login $DOCKER_URL --username $env:DOCKER_USERNAME --password-stdin
    if ($LASTEXITCODE -ne 0) { throw "Docker login failed." }
    Invoke-Checked "docker" @("push", (Get-ImageName))
}

switch ($Command.ToLowerInvariant()) {
    "all" { Deps; Build }
    "build" { Build }
    "deps" { Deps }
    "generate-proto" { Generate-Proto }
    "clean" { Clean }
    "image" { Image }
    "docker" { Image }
    "deploy" { Deploy }
    default {
        Write-Output "Usage: .\makefile.ps1 <target>"
        Write-Output "Targets: all, build, deps, generate-proto, clean, image, deploy"
    }
}
