package com.antigravity.mobile.ui.components

import com.antigravity.mobile.data.model.ConversationItem
import com.antigravity.mobile.data.model.ConversationStatus
import com.antigravity.mobile.ui.util.L10n
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotEquals
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Before
import org.junit.Test
import java.util.Locale

class StatusBadgeTest {

    private lateinit var originalLocale: Locale

    @Before
    fun setUp() {
        originalLocale = Locale.getDefault()
        Locale.setDefault(Locale.SIMPLIFIED_CHINESE)
        L10n.setLanguagePreference("zh")
    }

    @After
    fun tearDown() {
        Locale.setDefault(originalLocale)
        L10n.setLanguagePreference("system")
    }

    @Test
    fun `idle status with active subagent or swarm resolves to localized running badge instead of raw IDLE`() {
        val subagentWorking = ConversationItem(
            id = "conv-subagent",
            title = "上下文长度超出检查",
            status = ConversationStatus.IDLE,
            hasRunningTasks = false,
            hasRunningSubagents = true
        )
        assertTrue(subagentWorking.isWorking)
        val subagentSpec = resolveStatusBadgeSpec(
            status = subagentWorking.status,
            hasRunningTasks = subagentWorking.hasRunningTasks,
            isWorking = subagentWorking.isWorking,
            actionKind = subagentWorking.actionKind
        )
        assertNotNull(subagentSpec)
        assertEquals(StatusBadgeKind.RUNNING, subagentSpec!!.kind)
        assertEquals("运行中", subagentSpec.label)
        assertFalse(subagentSpec.isTerminal)

        val swarmWorking = ConversationItem(
            id = "conv-swarm",
            title = "蜂群任务",
            status = ConversationStatus.IDLE,
            hasRunningTasks = false,
            hasSwarm = true,
            swarmWorkingCount = 2,
            swarmTotalMembers = 4
        )
        assertTrue(swarmWorking.isWorking)
        val swarmSpec = resolveStatusBadgeSpec(
            status = swarmWorking.status,
            hasRunningTasks = swarmWorking.hasRunningTasks,
            isWorking = swarmWorking.isWorking,
            actionKind = swarmWorking.actionKind
        )
        assertNotNull(swarmSpec)
        assertEquals(StatusBadgeKind.RUNNING, swarmSpec!!.kind)
        assertEquals("运行中", swarmSpec.label)
        assertFalse(swarmSpec.isTerminal)
    }

    @Test
    fun `idle status with blocking running tasks resolves to terminal running command badge`() {
        val cmdWorking = ConversationItem(
            id = "conv-cmd",
            title = "构建任务",
            status = ConversationStatus.IDLE,
            hasRunningTasks = true
        )
        assertTrue(cmdWorking.isWorking)
        val spec = resolveStatusBadgeSpec(
            status = cmdWorking.status,
            hasRunningTasks = cmdWorking.hasRunningTasks,
            isWorking = cmdWorking.isWorking
        )
        assertNotNull(spec)
        assertEquals(StatusBadgeKind.RUNNING_COMMAND, spec!!.kind)
        assertEquals("运行命令", spec.label)
        assertTrue(spec.isTerminal)
    }

    @Test
    fun `idle and unknown statuses without active work return null and never render raw enum strings`() {
        assertNull(
            resolveStatusBadgeSpec(
                status = ConversationStatus.IDLE,
                hasRunningTasks = false,
                isWorking = false
            )
        )
        assertNull(
            resolveStatusBadgeSpec(
                status = ConversationStatus.UNKNOWN,
                hasRunningTasks = false,
                isWorking = false
            )
        )
    }

    @Test
    fun `unknown or cancelled status with active working state renders running badge`() {
        val unknownWorking = resolveStatusBadgeSpec(
            status = ConversationStatus.UNKNOWN,
            hasRunningTasks = false,
            isWorking = true
        )
        assertNotNull(unknownWorking)
        assertEquals(StatusBadgeKind.RUNNING, unknownWorking!!.kind)
        assertEquals("运行中", unknownWorking.label)

        val cancelledWorking = resolveStatusBadgeSpec(
            status = ConversationStatus.CANCELLED,
            hasRunningTasks = false,
            isWorking = true
        )
        assertNotNull(cancelledWorking)
        assertEquals(StatusBadgeKind.RUNNING, cancelledWorking!!.kind)

        val cancelledIdle = resolveStatusBadgeSpec(
            status = ConversationStatus.CANCELLED,
            hasRunningTasks = false,
            isWorking = false
        )
        assertNotNull(cancelledIdle)
        assertEquals(StatusBadgeKind.CANCELLED, cancelledIdle!!.kind)
        assertEquals("已中止", cancelledIdle.label)
    }

    @Test
    fun `action and error statuses preserve priority and actionKind labels`() {
        assertEquals(
            "待审批",
            resolveStatusBadgeSpec(
                status = ConversationStatus.ACTION,
                hasRunningTasks = true,
                isWorking = true,
                actionKind = "APPROVAL"
            )?.label
        )
        assertEquals(
            "待回答",
            resolveStatusBadgeSpec(
                status = ConversationStatus.ACTION,
                actionKind = "question"
            )?.label
        )
        assertEquals(
            "待确认计划",
            resolveStatusBadgeSpec(
                status = ConversationStatus.ACTION,
                actionKind = "proceed"
            )?.label
        )
        assertEquals(
            "待确认",
            resolveStatusBadgeSpec(
                status = ConversationStatus.ACTION,
                actionKind = null
            )?.label
        )
        assertEquals(
            "异常",
            resolveStatusBadgeSpec(
                status = ConversationStatus.ERROR,
                hasRunningTasks = false,
                isWorking = false
            )?.label
        )
    }

    @Test
    fun `exhaustive matrix never leaks raw enum labels like IDLE or UNKNOWN`() {
        val actionKinds = listOf(null, "approval", "question", "proceed", "other")
        for (status in ConversationStatus.entries) {
            for (hasRunningTasks in listOf(false, true)) {
                for (isWorking in listOf(false, true)) {
                    for (actionKind in actionKinds) {
                        val spec = resolveStatusBadgeSpec(
                            status = status,
                            hasRunningTasks = hasRunningTasks,
                            isWorking = isWorking,
                            actionKind = actionKind
                        )
                        if (spec != null) {
                            assertNotEquals("Must never leak IDLE", "IDLE", spec.label)
                            assertNotEquals("Must never leak UNKNOWN", "UNKNOWN", spec.label)
                            assertNotEquals("Must never leak raw enum name", status.raw, spec.label)
                            assertTrue("Label must not be blank", spec.label.isNotBlank())
                        }
                    }
                }
            }
        }
    }

    @Test
    fun `english localization renders localized working and running command labels`() {
        L10n.setLanguagePreference("en")
        val running = resolveStatusBadgeSpec(
            status = ConversationStatus.IDLE,
            hasRunningTasks = false,
            isWorking = true
        )
        assertEquals(StatusBadgeKind.RUNNING, running?.kind)
        assertEquals("Running", running?.label)

        val runningCmd = resolveStatusBadgeSpec(
            status = ConversationStatus.IDLE,
            hasRunningTasks = true,
            isWorking = true
        )
        assertEquals(StatusBadgeKind.RUNNING_COMMAND, runningCmd?.kind)
        assertEquals("Running cmd", runningCmd?.label)
    }
}
