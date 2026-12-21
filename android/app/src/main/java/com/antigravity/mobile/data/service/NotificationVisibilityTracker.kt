package com.antigravity.mobile.data.service

/** Tracks whether a task's conversation is already visible in the foreground UI. */
object NotificationVisibilityTracker {
    @Volatile
    private var appForeground = false

    @Volatile
    private var visibleCascadeId: String? = null

    @Volatile
    private var visibleGatewayId: String? = null

    fun setAppForeground(foreground: Boolean) {
        appForeground = foreground
    }

    fun setVisibleConversation(cascadeId: String?, gatewayId: String?) {
        visibleCascadeId = cascadeId?.trim()?.takeIf { it.isNotEmpty() }
        visibleGatewayId = gatewayId?.trim()?.takeIf { it.isNotEmpty() }
    }

    fun isViewing(cascadeId: String?, gatewayId: String? = null): Boolean {
        val cid = cascadeId?.trim().orEmpty()
        if (!appForeground || cid.isEmpty() || visibleCascadeId != cid) return false
        val expectedGateway = gatewayId?.trim().orEmpty()
        val currentGateway = visibleGatewayId.orEmpty()
        return expectedGateway.isEmpty() || currentGateway.isEmpty() || expectedGateway == currentGateway
    }

    internal fun resetForTest() {
        appForeground = false
        visibleCascadeId = null
        visibleGatewayId = null
    }
}
