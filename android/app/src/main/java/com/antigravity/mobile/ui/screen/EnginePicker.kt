package com.antigravity.mobile.ui.screen

import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.Check
import androidx.compose.material.icons.filled.KeyboardArrowDown
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.Icon
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.ModalBottomSheet
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.material3.rememberModalBottomSheetState
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.role
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import com.antigravity.mobile.data.model.GatewayProfile
import com.antigravity.mobile.data.service.EngineRoute
import com.antigravity.mobile.ui.components.EngineBrandIcon
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.launch

@OptIn(ExperimentalMaterial3Api::class)
@Composable
internal fun EnginePicker(
    profile: GatewayProfile,
    modifier: Modifier = Modifier,
    joinedCapsule: Boolean = false
) {
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    val sheetState = rememberModalBottomSheetState(skipPartiallyExpanded = true)
    var isSheetVisible by remember(profile.id) { mutableStateOf(false) }
    var pending by remember(profile.id) { mutableStateOf<String?>(null) }
    val palette = MaterialTheme.colorScheme
    val options = remember {
        listOf(
            EngineOption("antigravity", "AGY", "Antigravity"),
            EngineOption("codex", "Codex", "Codex Desktop"),
            EngineOption("opencode", "OpenCode", "OpenCode Desktop")
        )
    }
    val selectedEngine = pending ?: profile.selectedEngine
    val selected = options.firstOrNull { it.id == selectedEngine } ?: options.first()
    var engineVersions by remember(profile.id) {
        mutableStateOf(EngineRoute.cachedDesktopVersions(profile.id))
    }
    var isLoadingStatus by remember(profile.id) { mutableStateOf(false) }
    var statusError by remember(profile.id) { mutableStateOf<String?>(null) }
    var actionMessage by remember(profile.id) { mutableStateOf<String?>(null) }

    androidx.compose.runtime.LaunchedEffect(isSheetVisible, profile.id) {
        if (!isSheetVisible) return@LaunchedEffect
        val cached = EngineRoute.cachedDesktopVersions(profile.id)
        if (cached != null) {
            engineVersions = cached
        }
        statusError = null
        val shouldRefresh = cached == null || !EngineRoute.hasFreshDesktopVersions(profile.id)
        if (!shouldRefresh) {
            isLoadingStatus = false
            return@LaunchedEffect
        }
        // Opening the picker never blocks on or advertises a status request. Show cached values
        // when available, otherwise show an unknown state while this refresh runs quietly.
        isLoadingStatus = false
        try {
            engineVersions = EngineRoute.desktopVersions(profile.id)
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (error: Exception) {
            statusError = error.message ?: "无法读取电脑端引擎状态"
        }
    }

    Surface(
        modifier = modifier
            .clip(RoundedCornerShape(999.dp))
            .clickable(role = Role.Button, onClick = { if (pending == null) isSheetVisible = true })
            .semantics {
                role = Role.Button
                contentDescription = "切换引擎，当前为 ${selected.shortLabel}"
            },
        color = if (joinedCapsule) Color.Transparent else palette.onSurface.copy(alpha = 0.07f),
        contentColor = palette.onSurface
    ) {
        Row(
            modifier = Modifier.padding(
                horizontal = 8.dp,
                vertical = if (joinedCapsule) 6.dp else 4.dp
            ),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(3.dp)
        ) {
            EngineBrandIcon(selected.id, Modifier.size(15.dp))
            Text(selected.shortLabel, fontSize = 11.sp, fontWeight = FontWeight.SemiBold, maxLines = 1)
            Icon(Icons.Default.KeyboardArrowDown, contentDescription = null, modifier = Modifier.size(14.dp), tint = palette.onSurface.copy(alpha = 0.65f))
        }
    }

    if (isSheetVisible) {
        ModalBottomSheet(
            onDismissRequest = { if (pending == null) isSheetVisible = false },
            sheetState = sheetState,
            containerColor = palette.surface,
            tonalElevation = 6.dp
        ) {
            Column(
                modifier = Modifier
                    .fillMaxWidth()
                    .padding(start = 20.dp, end = 20.dp, bottom = 28.dp),
                verticalArrangement = Arrangement.spacedBy(10.dp)
            ) {
                Row(verticalAlignment = Alignment.CenterVertically) {
                    Column(modifier = Modifier.weight(1f)) {
                        Text("选择引擎", fontSize = 20.sp, fontWeight = FontWeight.Bold, color = palette.onSurface)
                        Text("切换后新的会话将使用所选桌面端引擎", fontSize = 13.sp, color = palette.onSurface.copy(alpha = 0.62f))
                    }
                    TextButton(
                        onClick = {
                            scope.launch {
                                isLoadingStatus = true
                                statusError = null
                                try {
                                    engineVersions = EngineRoute.desktopVersions(profile.id, forceRefresh = true)
                                } catch (error: Exception) {
                                    statusError = error.message ?: "无法读取电脑端引擎状态"
                                } finally {
                                    isLoadingStatus = false
                                }
                            }
                        },
                        enabled = !isLoadingStatus && pending == null
                    ) {
                        Text(if (isLoadingStatus) "检查中" else "刷新")
                    }
                }
                Text("点按引擎即可切换；离线时会自动尝试启动", fontSize = 12.sp, color = palette.onSurface.copy(alpha = 0.58f))
                statusError?.let {
                    Text(it, fontSize = 12.sp, color = palette.error)
                }
                actionMessage?.let {
                    Text(it, fontSize = 12.sp, color = palette.primary)
                }
                options.forEach { option ->
                    val isSelected = selectedEngine == option.id
                    val engineStatus = engineVersions?.engines?.get(option.id)
                    Row(
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(8.dp)
                    ) {
                        Surface(
                            modifier = Modifier
                                .weight(1f)
                                .clip(RoundedCornerShape(16.dp))
                                .clickable(enabled = pending == null) {
                                    val cachedAtTap = engineVersions
                                        ?: EngineRoute.cachedDesktopVersions(profile.id)
                                    pending = option.id
                                    actionMessage = null
                                    statusError = null
                                    isLoadingStatus = false
                                    scope.launch {
                                        try {
                                            // Optimistically show and close on the requested engine.
                                            // The engine switch does not wait for the desktop-status query.
                                            sheetState.hide()
                                            isSheetVisible = false
                                            if (!isSelected) EngineRoute.switch(profile.id, option.id)

                                            // Refresh connectivity and preserve the previous
                                            // auto-launch behavior in the background.
                                            scope.launch {
                                                try {
                                                    val versions = cachedAtTap
                                                        ?.takeIf { EngineRoute.hasFreshDesktopVersions(profile.id) }
                                                        ?: EngineRoute.desktopVersions(profile.id)
                                                    engineVersions = versions
                                                    val status = versions.engines[option.id]
                                                    if ((option.id == "codex" || status?.connected != true) &&
                                                        status?.launchSupported == true
                                                    ) {
                                                        EngineRoute.launchDesktop(profile.id, option.id)
                                                        engineVersions = EngineRoute.desktopVersions(
                                                            profile.id,
                                                            forceRefresh = true
                                                        )
                                                    }
                                                } catch (cancelled: CancellationException) {
                                                    throw cancelled
                                                } catch (error: Exception) {
                                                    android.widget.Toast.makeText(
                                                        context,
                                                        error.message ?: "${option.shortLabel} 状态刷新失败",
                                                        android.widget.Toast.LENGTH_LONG
                                                    ).show()
                                                }
                                            }
                                        } catch (cancelled: CancellationException) {
                                            throw cancelled
                                        } catch (error: Exception) {
                                            actionMessage = error.message ?: "切换引擎失败，当前引擎保持不变"
                                            android.widget.Toast.makeText(
                                                context,
                                                actionMessage,
                                                android.widget.Toast.LENGTH_LONG
                                            ).show()
                                        } finally {
                                            pending = null
                                            isLoadingStatus = false
                                        }
                                    }
                                },
                            color = if (isSelected) palette.primary.copy(alpha = 0.13f) else palette.onSurface.copy(alpha = 0.045f),
                            contentColor = palette.onSurface
                        ) {
                            Row(
                                modifier = Modifier.padding(horizontal = 16.dp, vertical = 14.dp),
                                verticalAlignment = Alignment.CenterVertically
                            ) {
                                EngineBrandIcon(option.id, Modifier.size(24.dp))
                                Spacer(Modifier.width(12.dp))
                                Column(modifier = Modifier.weight(1f)) {
                                    Row(
                                        verticalAlignment = Alignment.CenterVertically,
                                        horizontalArrangement = Arrangement.spacedBy(6.dp)
                                    ) {
                                        Text(option.shortLabel, fontSize = 15.sp, fontWeight = FontWeight.SemiBold, maxLines = 1)
                                        if (isLoadingStatus) {
                                            CircularProgressIndicator(
                                                modifier = Modifier.size(12.dp),
                                                strokeWidth = 1.5.dp,
                                                color = palette.primary
                                            )
                                        } else {
                                            Text(
                                                when (engineStatus?.connected) {
                                                    true -> "在线"
                                                    false -> "离线"
                                                    null -> "未知"
                                                },
                                                fontSize = 11.sp,
                                                lineHeight = 13.sp,
                                                color = when (engineStatus?.connected) {
                                                    true -> Color(0xFF2E7D32)
                                                    false -> Color(0xFFC62828)
                                                    null -> palette.onSurface.copy(alpha = 0.5f)
                                                }
                                            )
                                        }
                                    }
                                    Text(option.description, fontSize = 12.sp, color = palette.onSurface.copy(alpha = 0.58f))
                                }
                                if (isSelected) Icon(Icons.Default.Check, contentDescription = "当前", tint = palette.primary)
                            }
                        }
                    }
                }
            }
        }
    }
}

private data class EngineOption(
    val id: String,
    val shortLabel: String,
    val description: String
)
