GO ?= go
MAC_SIGN_IDENTITY ?= -
MAC_SIGN_FLAGS ?= --timestamp=none
BUILD := $(CURDIR)/.build
BIN := $(BUILD)/bin
MAC_APP_ICON := $(BUILD)/XFolder.icns

export GOCACHE := $(BUILD)/cache
export GOMODCACHE := $(BUILD)/modules
export GOPATH := $(BUILD)/go
export GOTMPDIR := $(BUILD)/tmp
export TMPDIR := $(GOTMPDIR)
export GOENV := off
export GOTOOLCHAIN := local

.PHONY: check desktop mac-app windows-desktop windows-arm64-desktop tui linux-tui linux-desktop-package

check: | $(GOTMPDIR)
	$(GO) build -tags "$(strip desktop production $(DESKTOP_TAGS))" ./...

desktop: | $(GOTMPDIR)
	$(GO) build -tags "$(strip desktop production $(DESKTOP_TAGS))" -o "$(BIN)/xfolder-desktop" ./cmd/desktop

$(MAC_APP_ICON): cmd/desktop/ui/app-icon.png | $(GOTMPDIR)
	mkdir -p "$(BUILD)/XFolder.iconset"
	set -e; for size in 16 32 128 256 512; do \
		double=$$((size * 2)); \
		/usr/bin/sips -z "$$size" "$$size" "$<" --out "$(BUILD)/XFolder.iconset/icon_$${size}x$${size}.png" >/dev/null; \
		/usr/bin/sips -z "$$double" "$$double" "$<" --out "$(BUILD)/XFolder.iconset/icon_$${size}x$${size}@2x.png" >/dev/null; \
	done
	/usr/bin/iconutil -c icns "$(BUILD)/XFolder.iconset" -o "$@"

mac-app: $(MAC_APP_ICON) | $(GOTMPDIR)
	mkdir -p "$(BIN)/XFolder.app/Contents/MacOS" "$(BIN)/XFolder.app/Contents/Resources"
	cp cmd/desktop/Info.plist "$(BIN)/XFolder.app/Contents/Info.plist"
	/usr/libexec/PlistBuddy -c "Set :CFBundleShortVersionString $$(cat cmd/desktop/VERSION)" "$(BIN)/XFolder.app/Contents/Info.plist"
	cp README.md "$(BIN)/XFolder.app/Contents/Resources/README.md"
	cp "$(MAC_APP_ICON)" "$(BIN)/XFolder.app/Contents/Resources/XFolder.icns"
	min_version="$$(/usr/libexec/PlistBuddy -c 'Print :LSMinimumSystemVersion' cmd/desktop/Info.plist)" && \
	CGO_CFLAGS="$${CGO_CFLAGS:--O2 -g} -mmacosx-version-min=$$min_version" \
	CGO_LDFLAGS="$${CGO_LDFLAGS:--O2 -g} -mmacosx-version-min=$$min_version" \
	$(GO) build -tags desktop,production -o "$(BIN)/XFolder.app/Contents/MacOS/XFolder" ./cmd/desktop
	codesign --force --sign "$(MAC_SIGN_IDENTITY)" $(MAC_SIGN_FLAGS) "$(BIN)/XFolder.app"

windows-desktop: | $(GOTMPDIR)
	CGO_ENABLED=0 GOOS=windows GOARCH=amd64 $(GO) build -tags desktop,production -ldflags=-H=windowsgui -o "$(BIN)/XFolder-windows-amd64.exe" ./cmd/desktop

windows-arm64-desktop: | $(GOTMPDIR)
	CGO_ENABLED=0 GOOS=windows GOARCH=arm64 $(GO) build -tags desktop,production -ldflags=-H=windowsgui -o "$(BIN)/XFolder-windows-arm64.exe" ./cmd/desktop

tui: | $(GOTMPDIR)
	$(GO) build -o "$(BIN)/xfolder-tui" ./cmd/tui

linux-tui: | $(GOTMPDIR)
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 $(GO) build -o "$(BIN)/xfolder-tui-linux-amd64" ./cmd/tui
	CGO_ENABLED=0 GOOS=linux GOARCH=arm64 $(GO) build -o "$(BIN)/xfolder-tui-linux-arm64" ./cmd/tui

linux-desktop-package: | $(GOTMPDIR)
	test "$$(uname -s)" = Linux
	tags="$(DESKTOP_TAGS)"; if test -z "$$tags" && pkg-config --exists webkit2gtk-4.1; then tags=webkit2_41; fi; $(MAKE) desktop DESKTOP_TAGS="$$tags"
	install -D -m 0755 "$(BIN)/xfolder-desktop" "$(BUILD)/linux-package/bin/xfolder"
	install -D -m 0644 cmd/desktop/dev.xfolder.Desktop.desktop "$(BUILD)/linux-package/share/applications/dev.xfolder.Desktop.desktop"
	if command -v desktop-file-validate >/dev/null; then desktop-file-validate "$(BUILD)/linux-package/share/applications/dev.xfolder.Desktop.desktop"; fi
	tar -C "$(BUILD)/linux-package" -czf "$(BIN)/xfolder-linux-$$($(GO) env GOARCH).tar.gz" bin/xfolder share/applications/dev.xfolder.Desktop.desktop

$(GOTMPDIR):
	mkdir -p "$@"

.PHONY: ios-simulator ios-device
IOS_DEVELOPER_DIR ?= $(if $(DEVELOPER_DIR),$(DEVELOPER_DIR),$(shell xcode-select -p))
IOS_SIMULATOR_SDK ?= $(IOS_DEVELOPER_DIR)/Platforms/iPhoneSimulator.platform/Developer/SDKs/iPhoneSimulator.sdk
IOS_SWIFTC ?= $(IOS_DEVELOPER_DIR)/Toolchains/XcodeDefault.xctoolchain/usr/bin/swiftc
IOS_DEVICE_SDK ?= $(IOS_DEVELOPER_DIR)/Platforms/iPhoneOS.platform/Developer/SDKs/iPhoneOS.sdk

ios-simulator: | $(GOTMPDIR)
	mkdir -p "$(BIN)/XFolder Mobile.app"
	cp cmd/mobile/ios/Info.plist "$(BIN)/XFolder Mobile.app/Info.plist"
	"$(IOS_SWIFTC)" -parse-as-library -target arm64-apple-ios18.0-simulator -sdk "$(IOS_SIMULATOR_SDK)" -module-cache-path "$(BUILD)/swift-cache" -o "$(BIN)/XFolder Mobile.app/XFolderMobile" cmd/mobile/ios/*.swift
	codesign --force --sign - --timestamp=none "$(BIN)/XFolder Mobile.app"

ios-device: | $(GOTMPDIR)
	test -n "$(IOS_SIGN_IDENTITY)" && test -r "$(IOS_PROVISIONING_PROFILE)" && test -r "$(IOS_ENTITLEMENTS)"
	mkdir -p "$(BIN)/iOS Device/XFolder Mobile.app"
	cp cmd/mobile/ios/Info.plist "$(BIN)/iOS Device/XFolder Mobile.app/Info.plist"
	cp "$(IOS_PROVISIONING_PROFILE)" "$(BIN)/iOS Device/XFolder Mobile.app/embedded.mobileprovision"
	"$(IOS_SWIFTC)" -parse-as-library -target arm64-apple-ios18.0 -sdk "$(IOS_DEVICE_SDK)" -module-cache-path "$(BUILD)/swift-cache" -o "$(BIN)/iOS Device/XFolder Mobile.app/XFolderMobile" cmd/mobile/ios/*.swift
	codesign --force --sign "$(IOS_SIGN_IDENTITY)" --entitlements "$(IOS_ENTITLEMENTS)" --generate-entitlement-der "$(BIN)/iOS Device/XFolder Mobile.app"
	codesign --verify --strict "$(BIN)/iOS Device/XFolder Mobile.app"

ANDROID_SDK_ROOT ?= $(ANDROID_HOME)
ANDROID_API ?= 35
ANDROID_TOOLS ?= 35.0.0
ANDROID_BUILD := $(BUILD)/android
ANDROID_PLATFORM := $(ANDROID_SDK_ROOT)/platforms/android-$(ANDROID_API)/android.jar
ANDROID_TOOLCHAIN := $(ANDROID_SDK_ROOT)/build-tools/$(ANDROID_TOOLS)

.PHONY: android-aligned android-apk android-release
android-aligned: | $(GOTMPDIR)
	test -f "$(ANDROID_PLATFORM)"
	mkdir -p "$(ANDROID_BUILD)/classes" "$(ANDROID_BUILD)/dex" "$(BIN)"
	javac --release 8 -classpath "$(ANDROID_PLATFORM)" -d "$(ANDROID_BUILD)/classes" cmd/mobile/android/*.java
	"$(ANDROID_TOOLCHAIN)/d8" --min-api 26 --lib "$(ANDROID_PLATFORM)" --output "$(ANDROID_BUILD)/dex" $$(find "$(ANDROID_BUILD)/classes" -name '*.class')
	"$(ANDROID_TOOLCHAIN)/aapt2" link -o "$(ANDROID_BUILD)/unsigned.apk" -I "$(ANDROID_PLATFORM)" --manifest cmd/mobile/android/AndroidManifest.xml
	zip -j -q "$(ANDROID_BUILD)/unsigned.apk" "$(ANDROID_BUILD)/dex/classes.dex"
	"$(ANDROID_TOOLCHAIN)/zipalign" -f 4 "$(ANDROID_BUILD)/unsigned.apk" "$(ANDROID_BUILD)/aligned.apk"

android-apk: android-aligned
	test -f "$(ANDROID_BUILD)/debug.jks" || keytool -genkeypair -keystore "$(ANDROID_BUILD)/debug.jks" -alias xfolder-debug -storepass android -keypass android -keyalg RSA -keysize 2048 -validity 10000 -dname "CN=XFolder Debug"
	"$(ANDROID_TOOLCHAIN)/apksigner" sign --ks "$(ANDROID_BUILD)/debug.jks" --ks-pass pass:android --out "$(BIN)/XFolder-Mobile-debug.apk" "$(ANDROID_BUILD)/aligned.apk"

android-release: android-aligned
	test -r "$(ANDROID_KEYSTORE)" && test -n "$(ANDROID_KEY_ALIAS)"
	"$(ANDROID_TOOLCHAIN)/apksigner" sign --ks "$(ANDROID_KEYSTORE)" --ks-key-alias "$(ANDROID_KEY_ALIAS)" --out "$(BIN)/XFolder-Mobile.apk" "$(ANDROID_BUILD)/aligned.apk"
	"$(ANDROID_TOOLCHAIN)/apksigner" verify "$(BIN)/XFolder-Mobile.apk"
