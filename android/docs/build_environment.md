# Android Build Environment & Toolchain Specification

This document defines the official build environment, toolchain versions, product flavor, and compilation commands for the **Multi Agent** Android application.

## 🛠 Core Toolchain Versions

| Component | Version | Description |
| :--- | :--- | :--- |
| **Gradle** | `9.7.1` | Gradle build system (`gradle-9.7.1-bin.zip`) |
| **Android Gradle Plugin (AGP)** | `9.3.1` | Android build plugin for Gradle |
| **Kotlin** | `2.2.10` | Kotlin programming language |
| **Compose Compiler Plugin** | `2.2.10` | Jetpack Compose compiler plugin |
| **Kotlin Serialization Plugin** | `2.0.21` | Kotlinx serialization compiler plugin |
| **Java / JVM Target** | `17` | Source and Target compatibility (Temurin JDK 17 recommended) |

---

## 📱 Android SDK & Product Flavor Configurations

| Setting | Value |
| :--- | :--- |
| **Namespace** | `com.antigravity.mobile` |
| **Compile SDK** | `36` (Android 16) |
| **Target SDK** | `36` (Android 16) |
| **Min SDK** | `26` (Android 8.0 Oreo) |
| **Version Name** | `1.3.7-beta.4` |
| **Version Code** | `95` |

### Product Flavor (`distribution`)

| Flavor | Application ID | Target Channel & Behavior |
| :--- | :--- | :--- |
| **`direct`** | `vip.yzxj.muliagent` | Internal/direct-install build. Includes the existing SHA-256 verified in-app self-update (`REQUEST_INSTALL_PACKAGES`) and inline media picker. |

> **Signing note**: Official `direct` releases are signed with an out-of-repo private release keystore configured via gitignored `android/local.properties` or `MGY_KEYSTORE_*` environment variables (never commit `.jks` / `.keystore` files). Debug builds always use the standard Android debug keystore.

---

## 🎨 UI & Framework Libraries

- **Jetpack Compose BOM**: `2024.04.01`
- **Compose Material 3**: `1.3.1`
- **Navigation Compose**: `2.7.7`
- **Lifecycle & ViewModel**: `2.7.0`
- **Activity Compose**: `1.8.2`
- **Coil Compose & SVG**: `2.6.0`

---

## 🌐 Networking & Utilities

- **OkHttp & Logging Interceptor**: `4.12.0`
- **Kotlinx Serialization JSON**: `1.6.3`
- **Kotlinx Coroutines Android**: `1.8.0`
- **AndroidX Security Crypto**: `1.1.0-alpha06`
- **ZXing Core & Android Embedded (QR Code)**: `3.5.3` / `4.3.0`

---

## 🚀 Build & Compilation Instructions

Always run commands from `android/` using the bundled Gradle wrapper:

```bash
cd android

# Fast Kotlin release compilation gate (recommended before pushing changes)
./gradlew compileReleaseKotlin

# Build the single internal APK and copy it to android/build/distributions/Multi Agent.apk
./gradlew :app:assembleMultiAgent

```

The `assembleMultiAgent` artifact uses the local Android debug key until an internal
keystore is configured. It is suitable for private testing and same-key updates.

## Internal network installation

The direct build already includes the Android APK installer. The simplest distribution path is:

1. Build `android/build/distributions/Multi Agent.apk` with `./gradlew :app:assembleMultiAgent`.
2. Upload that APK as an asset in a GitHub Release for the configured repository.
3. Open the app's update entry in Settings. It checks the release metadata, downloads the APK,
   verifies its checksum and signing certificate, then opens the Android package installer.
4. On the first install, allow **Install unknown apps** for Multi Agent when Android prompts for it.

The APK must be rebuilt and uploaded with a higher `versionCode`/`versionName`. Debug-signed internal
updates only work when every build is produced with the same machine's debug key. For a team-wide
internal channel, configure one private keystore in `android/local.properties` or the `MGY_KEYSTORE_*`
environment variables and keep that keystore private. A self-hosted server can also be used, but the
current updater expects the GitHub Releases metadata format and would need a small endpoint adapter
for a custom manifest URL.
