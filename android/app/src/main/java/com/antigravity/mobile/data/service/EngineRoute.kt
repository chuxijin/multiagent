package com.antigravity.mobile.data.service

import com.antigravity.mobile.data.model.GatewayRuntimeState
import com.antigravity.mobile.data.model.EngineDesktopVersionsResponse
import android.os.SystemClock
import java.util.concurrent.ConcurrentHashMap
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock
import okhttp3.Request

internal object EngineRoute {
    private const val DESKTOP_VERSIONS_CACHE_TTL_MS = 20_000L

    private data class DesktopVersionsCacheEntry(
        val value: EngineDesktopVersionsResponse,
        val fetchedAtElapsedMs: Long
    )

    private val desktopVersionsCache = ConcurrentHashMap<String, DesktopVersionsCacheEntry>()
    private val desktopVersionsRefreshMutex = Mutex()

    val isCodex: Boolean get() = GatewayProfileStore.sharedOrNull()?.activeProfile?.codexEnabled == true
    val selectedEngine: String get() = GatewayProfileStore.sharedOrNull()?.activeProfile?.selectedEngine ?: "antigravity"

    fun attach(builder: Request.Builder, profileId: String? = GatewayRuntimeState.activeProfileId) {
        val engine = profileId?.let { GatewayProfileStore.sharedOrNull()?.profile(it)?.selectedEngine } ?: "antigravity"
        builder.header("X-Mgy-Engine", engine)
    }

    fun isOpenCode(profileId: String? = GatewayRuntimeState.activeProfileId): Boolean =
        profileId?.let { GatewayProfileStore.sharedOrNull()?.profile(it)?.openCodeEnabled } == true

    internal fun cachedDesktopVersions(profileId: String): EngineDesktopVersionsResponse? =
        desktopVersionsCache[profileId]?.value

    internal fun hasFreshDesktopVersions(profileId: String): Boolean {
        val entry = desktopVersionsCache[profileId] ?: return false
        return SystemClock.elapsedRealtime() - entry.fetchedAtElapsedMs < DESKTOP_VERSIONS_CACHE_TTL_MS
    }

    internal fun invalidateDesktopVersions(profileId: String? = null) {
        if (profileId == null) desktopVersionsCache.clear()
        else desktopVersionsCache.remove(profileId)
    }

    suspend fun desktopVersions(
        profileId: String,
        forceRefresh: Boolean = false
    ): EngineDesktopVersionsResponse {
        val store = checkNotNull(GatewayProfileStore.sharedOrNull())
        check(profileId == store.activeProfileId)
        val cached = desktopVersionsCache[profileId]
        if (!forceRefresh && cached != null && hasFreshDesktopVersions(profileId)) {
            return cached.value
        }

        return desktopVersionsRefreshMutex.withLock {
            val latestCached = desktopVersionsCache[profileId]
            if (!forceRefresh && latestCached != null && hasFreshDesktopVersions(profileId)) {
                return@withLock latestCached.value
            }
            val fetched = store.runtimeApiClient()?.fetchEngineDesktopVersions()?.getOrThrow()
                ?: error("网关尚未连接")
            desktopVersionsCache[profileId] = DesktopVersionsCacheEntry(
                value = fetched,
                fetchedAtElapsedMs = SystemClock.elapsedRealtime()
            )
            fetched
        }
    }

    suspend fun launchDesktop(
        profileId: String,
        engine: String,
        onStatusUpdate: (String) -> Unit = {}
    ): Boolean {
        val store = checkNotNull(GatewayProfileStore.sharedOrNull())
        check(profileId == store.activeProfileId)
        val api = store.runtimeApiClient() ?: error("网关尚未连接")
        if (engine == "antigravity") {
            return when (val outcome = api.launchUpstreamAndWait("desktop", onStatusUpdate)) {
                is UpstreamLaunchOutcome.Connected -> true
                is UpstreamLaunchOutcome.Failed -> error(outcome.message)
                is UpstreamLaunchOutcome.TimedOut -> error(outcome.message)
            }
        }
        require(engine == "codex" || engine == "opencode")
        val result = api.launchEngineDesktop(engine).getOrThrow()
        if (!result.launchStarted && !result.connected) {
            error(result.error ?: "电脑端应用未能启动")
        }
        return result.connected
    }

    suspend fun switch(profileId: String, codex: Boolean) =
        switch(profileId, if (codex) "codex" else "antigravity")

    suspend fun switch(profileId: String, engine: String) {
        require(engine in setOf("antigravity", "codex", "opencode"))
        val store = checkNotNull(GatewayProfileStore.sharedOrNull())
        val epoch = GatewayRuntimeState.epoch
        check(profileId == store.activeProfileId)
        store.runtimeApiClient()?.confirmEngine(engine)?.getOrThrow() ?: error("网关尚未连接")
        if (epoch != GatewayRuntimeState.epoch || profileId != store.activeProfileId) return
        if (store.selectEngine(profileId, engine)) {
            GatewaySwitcher.onEngineChanged(profileId)
        }
    }
}
