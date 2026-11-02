#!/bin/sh
# Runs the Swift Testing suite on the tvOS simulator without xcodebuild (tvOS 26.5 platform is not installed
# on this host, so xcodebuild finds no tvOS destination). Cross-compiles with SwiftPM and runs in the simulator.
set -e
cd "$(dirname "$0")/.."
U="${1:-81050F5C-7ED4-47C7-8BC2-33C924D8331C}"
SDK="$(xcrun --sdk appletvsimulator --show-sdk-path)"
PLAT="$(xcrun --sdk appletvsimulator --show-sdk-platform-path)"
TRIPLE=arm64-apple-tvos17.0-simulator
swift build --build-tests --sdk "$SDK" --triple $TRIPLE --scratch-path .build-tvos-sim
(cd scripts/swt-runner && swift build --sdk "$SDK" --triple $TRIPLE)
BUNDLE=.build-tvos-sim/arm64-apple-tvos-simulator/debug/UXMPinnedTransportPackageTests.xctest/Contents/MacOS/UXMPinnedTransportPackageTests
RUNNER=scripts/swt-runner/.build/arm64-apple-tvos-simulator/debug/swt-runner
xcrun simctl boot "$U" 2>/dev/null || true
xcrun simctl bootstatus "$U" >/dev/null
SIMCTL_CHILD_DYLD_FRAMEWORK_PATH="$PLAT/Developer/Library/Frameworks" \
SIMCTL_CHILD_DYLD_LIBRARY_PATH="$PLAT/Developer/usr/lib" \
  xcrun simctl spawn "$U" "$PWD/$RUNNER" "$PWD/$BUNDLE"
