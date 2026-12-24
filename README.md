# MultiAgent

English · [简体中文](README_ZH.md)

MultiAgent is an independent community fork of the open-source mobile and gateway code in this repository. It includes a Go gateway, Android and iOS clients, and an embedded web client. It is not a Google product and is not affiliated with the upstream repository maintainers.

Some inherited application identifiers, service endpoints, and protocol names remain for compatibility. Their presence does not mean MultiAgent operates those services. See [PRIVACY.md](PRIVACY.md) before using network or push features.

## Project status

The repository is being prepared for independent builds and releases:

- Repository: <https://github.com/chuxijin/multiagent>
- Releases: <https://github.com/chuxijin/multiagent/releases>
- Issues: <https://github.com/chuxijin/multiagent/issues>

No MultiAgent release artifacts are published yet. Existing builds and the bundled gateway installer scripts still use the upstream release source. The Android updater will only be changed with a compatible signing key and a tested MultiAgent release.

## Build

### Go gateway

```powershell
go build ./cmd/gateway
```

The packaged Windows runtime uses the independent `mcg` executable, `~/.multiagent` data directory, and port `58910`. The upstream Multigravity instance uses `mgy`, `~/.multigravity`, and port `58900`; they have separate configuration, pairing state, and logs. See [`MCODEX_HANDOFF.md`](MCODEX_HANDOFF.md) for the deployment rules when both instances run on one computer.

### Android

```powershell
cd android
./gradlew.bat assembleDirectDebug
```

Release APKs require a signing configuration. Keep keystores and passwords out of Git; see `android/app/build.gradle.kts` for the supported configuration.

### iOS

Open the Xcode project under `ios/` on macOS. Independent bundle identifiers, signing, push services, and release settings need to be configured before distribution.

## Attribution and license

This fork contains work derived from the upstream project. The MIT license and its existing copyright notice are retained in [LICENSE](LICENSE); preserve those notices in redistributed copies.
