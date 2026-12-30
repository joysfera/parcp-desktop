#!/bin/bash
#
# Build PARCP Desktop for the system this runs on and pack it into out/.
# Runs on Linux, macOS (universal binary) and Windows (MSYS2 UCRT64 shell).
#
# HIDAPI is compiled from source and linked statically, so that the result
# is a single file which does not need any library to be installed first.

set -euo pipefail

HIDAPI_VERSION=0.16.0
# software OpenGL for the second Windows package
MESA_VERSION=26.3.3
MESA_SHA256=13e1eac06eae95235d9fc539479e76249aae620073db2a9f3724c25a4d92f48c

case "${GITHUB_REF:-}" in
	refs/tags/v*) VERSION=${GITHUB_REF#refs/tags/v} ;;
	*) VERSION=snapshot-$(git rev-parse --short=7 HEAD) ;;
esac

work=$PWD/build
rm -rf "$work" out
mkdir -p "$work" out

git -c advice.detachedHead=false clone -q --depth 1 -b "hidapi-$HIDAPI_VERSION" \
	https://github.com/libusb/hidapi "$work/hidapi"

cmake_args=(-G Ninja -DCMAKE_BUILD_TYPE=Release -DBUILD_SHARED_LIBS=OFF
	-DCMAKE_INSTALL_PREFIX="$work/prefix" -DCMAKE_INSTALL_LIBDIR=lib)
case "$(uname -s)" in
	Linux)
		os=linux
		cmake_args+=(-DHIDAPI_WITH_LIBUSB=OFF)
		;;
	Darwin)
		os=macos
		# oldest macOS supported by current Go
		export MACOSX_DEPLOYMENT_TARGET=13.0
		cmake_args+=("-DCMAKE_OSX_ARCHITECTURES=arm64;x86_64")
		;;
	MINGW*|MSYS*)
		os=windows
		;;
	*)
		echo "unsupported system $(uname -s)" >&2
		exit 1
		;;
esac

cmake -S "$work/hidapi" -B "$work/hidapi-build" "${cmake_args[@]}"
cmake --build "$work/hidapi-build"
cmake --install "$work/hidapi-build"

export PKG_CONFIG_PATH=$work/prefix/lib/pkgconfig
export CGO_ENABLED=1
# for the checks as well, or else everything would be compiled twice
export GOFLAGS=-trimpath
# Version is shown in the About dialog
ldflags="-s -w -X github.com/joysfera/parcp-desktop/ui.Version=$VERSION"

# Test programs do not contain the Fyne driver, which otherwise brings in some
# of the system libraries that the static HIDAPI needs.
case $os in
	linux) test_ldflags="$ldflags -extldflags=-ludev" ;;
	macos) test_ldflags="$ldflags '-extldflags=-framework IOKit -framework CoreFoundation -framework AppKit'" ;;
	windows) test_ldflags="$ldflags" ;;
esac

go vet ./...
go test -ldflags "$test_ldflags" ./...

case $os in
	linux)
		name=parcp-desktop-$VERSION-linux-$(uname -m)
		mkdir "$work/$name"
		# the static HIDAPI needs libudev, after it on the command line
		go build -ldflags "$ldflags -extldflags=-ludev" \
			-o "$work/$name/parcp-desktop" .
		ldd "$work/$name/parcp-desktop"
		install -m 644 linux/60-parcp-usb.rules linux/README.txt "$work/$name/"
		tar -C "$work" -czf "out/$name.tar.gz" "$name"
		;;

	macos)
		name=parcp-desktop-$VERSION-macos-universal
		app="$work/$name/PARCP Desktop.app"
		mkdir -p "$app/Contents/MacOS"
		for arch in arm64 amd64; do
			GOARCH=$arch go build -ldflags "$ldflags" \
				-o "$work/parcp-desktop-$arch" .
		done
		lipo -create -output "$app/Contents/MacOS/parcp-desktop" \
			"$work/parcp-desktop-arm64" "$work/parcp-desktop-amd64"
		number=${VERSION%%-*}
		[ "$number" = snapshot ] && number=0.0.0
		cat > "$app/Contents/Info.plist" <<EOF
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>CFBundleName</key><string>PARCP Desktop</string>
	<key>CFBundleIdentifier</key><string>com.parcp.parcp-desktop</string>
	<key>CFBundleExecutable</key><string>parcp-desktop</string>
	<key>CFBundlePackageType</key><string>APPL</string>
	<key>CFBundleShortVersionString</key><string>$number</string>
	<key>CFBundleVersion</key><string>$number</string>
	<key>LSMinimumSystemVersion</key><string>$MACOSX_DEPLOYMENT_TARGET</string>
	<key>NSHighResolutionCapable</key><true/>
</dict>
</plist>
EOF
		plutil -lint "$app/Contents/Info.plist"
		# ad-hoc signature: Apple Silicon refuses to run unsigned code
		codesign --force --sign - "$app"
		codesign --verify --strict "$app"
		lipo -info "$app/Contents/MacOS/parcp-desktop"
		otool -L "$app/Contents/MacOS/parcp-desktop"
		cp macos/README.txt "$work/$name/"
		ditto -c -k --keepParent "$work/$name" "out/$name.zip"
		;;

	windows)
		name=parcp-desktop-$VERSION-windows-x86_64
		mkdir "$work/$name"
		# windowsgui: do not open a console window along with the program
		go build -ldflags "$ldflags -H=windowsgui -extldflags=-static" \
			-o "$work/$name/parcp-desktop.exe" .
		dlls=$(objdump -p "$work/$name/parcp-desktop.exe" | grep 'DLL Name')
		echo "$dlls"
		if grep -qiE 'hidapi|libgcc|winpthread' <<< "$dlls"; then
			echo "the binary depends on a DLL that Windows does not have" >&2
			exit 1
		fi
		(cd "$work" && zip -qr "../out/$name.zip" "$name")

		# second package, for systems without an OpenGL driver
		mesa=mesa3d-$MESA_VERSION-release-msvc.7z
		curl -fsSL --retry 3 -o "$work/$mesa" \
			"https://github.com/pal1000/mesa-dist-win/releases/download/$MESA_VERSION/$mesa"
		echo "$MESA_SHA256  $work/$mesa" | sha256sum -c -
		soft=$name-software-opengl
		mkdir -p "$work/$soft/bin"
		7z e -y -o"$work/$soft/bin" "$work/$mesa" \
			x64/opengl32.dll x64/libgallium_wgl.dll > /dev/null
		ls "$work/$soft/bin/opengl32.dll" "$work/$soft/bin/libgallium_wgl.dll"
		cp "$work/$name/parcp-desktop.exe" "$work/$soft/bin/"
		for f in "PARCP Desktop.cmd" README.txt; do
			sed 's/$/\r/' "windows/$f" > "$work/$soft/$f"
		done
		(cd "$work" && zip -qr "../out/$soft.zip" "$soft")
		;;
esac

ls -l out
