package com.antigravity.mobile

import android.os.Bundle
import android.view.View
import androidx.activity.compose.setContent
import androidx.activity.ComponentActivity
import androidx.compose.animation.core.LinearEasing
import androidx.compose.animation.core.RepeatMode
import androidx.compose.animation.core.Animatable
import androidx.compose.animation.core.FastOutSlowInEasing
import androidx.compose.animation.core.animateFloat
import androidx.compose.animation.core.infiniteRepeatable
import androidx.compose.animation.core.rememberInfiniteTransition
import androidx.compose.animation.core.tween
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.offset
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Rect
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.Path
import androidx.compose.ui.graphics.StrokeCap
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.graphics.drawscope.clipPath
import androidx.compose.ui.graphics.drawscope.rotate
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import com.antigravity.mobile.data.service.GatewayProfileStore
import com.antigravity.mobile.data.service.NotificationSoundPlayer
import com.antigravity.mobile.data.service.PreferencesManager
import com.antigravity.mobile.data.model.GatewaySummarySnapshot
import kotlinx.coroutines.flow.MutableStateFlow
import kotlin.math.PI
import kotlin.math.cos
import kotlin.math.sin
import kotlin.math.sqrt

class RearScreenActivity : ComponentActivity() {
    private val soundPlayer = NotificationSoundPlayer()

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        window.decorView.systemUiVisibility = (
            View.SYSTEM_UI_FLAG_FULLSCREEN or
                View.SYSTEM_UI_FLAG_HIDE_NAVIGATION or
                View.SYSTEM_UI_FLAG_IMMERSIVE_STICKY
            )
        window.decorView.setBackgroundColor(android.graphics.Color.BLACK)
        val store = GatewayProfileStore.sharedOrNull()
        val profile = store?.activeProfile
        setContent {
            val emptySummaries = remember { MutableStateFlow(emptyMap<String, GatewaySummarySnapshot>()) }
            val summaries by (store?.summariesFlow ?: emptySummaries).collectAsState()
            val summary = summaries[profile?.id]
            val completionSound by remember { PreferencesManager(applicationContext).notificationCompleteSoundFlow }.collectAsState()
            var lastCompletedCount by remember { mutableIntStateOf(summary?.completedCount ?: -1) }
            LaunchedEffect(summary?.completedCount) {
                val completed = summary?.completedCount ?: return@LaunchedEffect
                if (lastCompletedCount >= 0 && completed > lastCompletedCount) {
                    soundPlayer.preview(applicationContext, completionSound)
                }
                lastCompletedCount = completed
            }
            val activityLine = when {
                summary == null -> "连接 MultiAgent 查看会话状态"
                summary.actionCount > 0 -> "${summary.actionCount} 个待确认 · ${summary.runningCount} 个运行中"
                summary.runningCount > 0 -> "${summary.runningCount} 个任务运行中"
                summary.unreadCount > 0 -> "${summary.unreadCount} 个会话有更新"
                else -> "暂无运行中的任务"
            }
            val hasAttention = (summary?.actionCount ?: 0) > 0
            MaterialTheme {
                RearStatusView(
                    gatewayName = profile?.resolvedDisplayName ?: "MultiAgent",
                    engineName = when (profile?.selectedEngine) {
                        "codex" -> "Codex"
                        "opencode" -> "OpenCode"
                        else -> "Antigravity"
                    },
                    activityLine = activityLine,
                    hasAttention = hasAttention,
                )
            }
        }
    }

    override fun onDestroy() {
        soundPlayer.stop()
        super.onDestroy()
    }
}

@Composable
private fun RearStatusView(gatewayName: String, engineName: String, activityLine: String, hasAttention: Boolean) {
    val isActive = activityLine.contains("运行中") || activityLine.contains("待确认")
    Column(
        modifier = Modifier
            .fillMaxSize()
            .background(Color.Black)
            .offset(x = 16.dp)
            .padding(start = 36.dp, top = 20.dp, end = 4.dp, bottom = 20.dp),
        horizontalAlignment = Alignment.CenterHorizontally,
        verticalArrangement = Arrangement.Center
    ) {
        Text("MULTIAGENT", color = Color(0xFFB9D9FF), fontSize = 12.sp, letterSpacing = 3.sp)
        Spacer(Modifier.height(2.dp))
        RearStatusOrb(isActive = isActive, hasAttention = hasAttention)
        Spacer(Modifier.height(2.dp))
        Text(activityLine, color = Color.White, fontSize = 16.sp, fontWeight = FontWeight.SemiBold, maxLines = 2)
        Spacer(Modifier.height(8.dp))
        Text(engineName, color = Color(0xFF8EC5FF), fontSize = 15.sp)
        Spacer(Modifier.height(6.dp))
        Text(gatewayName, color = Color(0xFF9A9A9A), fontSize = 12.sp, maxLines = 1)
        Spacer(Modifier.height(24.dp))
        Spacer(Modifier.width(34.dp).height(3.dp).background(Color(0xFF4D8DDB), CircleShape))
        Spacer(Modifier.height(12.dp))
        Text("使用系统返回键退出背屏", color = Color(0xFF777777), fontSize = 11.sp)
    }
}

@Composable
private fun RearStatusOrb(isActive: Boolean, hasAttention: Boolean) {
    val transition = rememberInfiniteTransition(label = "rear-orb")
    val eventPulse = remember { Animatable(0f) }
    LaunchedEffect(isActive, hasAttention) {
        eventPulse.snapTo(0f)
        eventPulse.animateTo(1f, animationSpec = tween(520, easing = FastOutSlowInEasing))
        eventPulse.animateTo(0f, animationSpec = tween(1_100, easing = FastOutSlowInEasing))
    }
    val rotation by transition.animateFloat(
        initialValue = 0f,
        targetValue = 360f,
        animationSpec = infiniteRepeatable(
            animation = tween(durationMillis = if (isActive) 9_000 else 24_000, easing = LinearEasing),
            repeatMode = RepeatMode.Restart
        ),
        label = "orb-rotation"
    )
    val pulse by transition.animateFloat(
        initialValue = 0f,
        targetValue = 1f,
        animationSpec = infiniteRepeatable(
            animation = tween(durationMillis = if (isActive) 2_600 else 5_200, easing = FastOutSlowInEasing),
            repeatMode = RepeatMode.Reverse
        ),
        label = "orb-pulse"
    )

    val cyan = if (hasAttention) Color(0xFFFFB86B) else Color(0xFF6BA9FF)
    val ice = Color(0xFFE8F3FF)
    val particleSeeds = remember {
        val count = 42
        val goldenAngle = PI.toFloat() * (3f - sqrt(5f))
        List(count) { index ->
            val y = 1f - 2f * (index + 0.5f) / count
            OrbParticleSeed(
                angle = index * goldenAngle,
                y = y,
                size = if (index % 7 == 0) 1.45f else 0.75f + (index % 3) * 0.16f,
                phase = index * 0.71f
            )
        }
    }
    val particleX = remember { FloatArray(particleSeeds.size) }
    val particleY = remember { FloatArray(particleSeeds.size) }
    val particleDepth = remember { FloatArray(particleSeeds.size) }
    Canvas(Modifier.width(220.dp).height(190.dp)) {
        val center = Offset(size.width / 2f, size.height / 2f)
        val radius = size.minDimension * 0.31f
        val pulseScale = 0.97f + pulse * 0.035f
        val sphereRadius = radius * pulseScale
        val orbitRadius = radius * 1.34f
        val activeAlpha = if (isActive) 1f else 0.68f
        val eventStrength = eventPulse.value

        drawCircle(
            brush = Brush.radialGradient(
                colors = listOf(cyan.copy(alpha = 0.28f * activeAlpha), Color(0xFF255A9B).copy(alpha = 0.08f), Color.Transparent),
                center = center,
                radius = radius * 1.85f
            ),
            radius = radius * 1.85f
        )
        rotate(rotation, pivot = center) {
            drawArc(
                color = ice.copy(alpha = 0.74f * activeAlpha),
                startAngle = 202f,
                sweepAngle = 78f,
                useCenter = false,
                topLeft = Offset(center.x - orbitRadius, center.y - orbitRadius * 0.78f),
                size = Size(orbitRadius * 2f, orbitRadius * 1.56f),
                style = Stroke(width = 1.2.dp.toPx(), cap = StrokeCap.Round)
            )
        }
        rotate(-rotation * 0.62f, pivot = center) {
            drawArc(
                color = cyan.copy(alpha = 0.34f * activeAlpha),
                startAngle = 18f,
                sweepAngle = 48f,
                useCenter = false,
                topLeft = Offset(center.x - orbitRadius * 0.92f, center.y - orbitRadius * 0.72f),
                size = Size(orbitRadius * 1.84f, orbitRadius * 1.44f),
                style = Stroke(width = 1.dp.toPx(), cap = StrokeCap.Round)
            )
        }

        val sphereBounds = Rect(
            center.x - sphereRadius,
            center.y - sphereRadius,
            center.x + sphereRadius,
            center.y + sphereRadius
        )
        val sphereClip = Path().apply { addOval(sphereBounds) }
        clipPath(sphereClip) {
            drawCircle(
                brush = Brush.radialGradient(
                    colors = listOf(
                        Color(0xFF183A63),
                        Color(0xFF071526),
                        Color(0xFF020711)
                    ),
                    center = Offset(center.x - sphereRadius * 0.28f, center.y - sphereRadius * 0.34f),
                    radius = sphereRadius * 1.65f
                ),
                radius = sphereRadius,
                center = center
            )

            // Soft particles create a holographic energy core without hard grid lines.
            particleSeeds.forEachIndexed { index, particle ->
                val theta = particle.angle + rotation * 0.0105f
                val ringRadius = sqrt((1f - particle.y * particle.y).coerceAtLeast(0f))
                val x = cos(theta) * ringRadius
                val z = sin(theta) * ringRadius
                particleX[index] = center.x + x * sphereRadius * 0.96f
                particleY[index] = center.y - particle.y * sphereRadius * 0.94f
                particleDepth[index] = z
            }
            for (index in particleSeeds.indices step 4) {
                val next = (index + 7) % particleSeeds.size
                if (particleDepth[index] > 0.12f && particleDepth[next] > 0.12f) {
                    drawLine(
                        color = ice.copy(alpha = (0.035f + pulse * 0.018f) * activeAlpha),
                        start = Offset(particleX[index], particleY[index]),
                        end = Offset(particleX[next], particleY[next]),
                        strokeWidth = 0.55.dp.toPx()
                    )
                }
            }
            particleSeeds.forEachIndexed { index, particle ->
                val depth = particleDepth[index]
                val frontFactor = ((depth + 0.2f) / 1.2f).coerceIn(0.12f, 1f)
                val shimmer = (0.72f + 0.28f * sin(rotation * 0.035f + particle.phase)).coerceIn(0.2f, 1f)
                val alpha = (0.16f + frontFactor * 0.66f) * shimmer * activeAlpha
                val point = Offset(particleX[index], particleY[index])
                if (depth > 0.48f && particle.size > 1.2f) {
                    drawCircle(cyan.copy(alpha = alpha * 0.22f), radius = 4.8.dp.toPx(), center = point)
                }
                drawCircle(
                    color = if (depth > 0.35f) ice.copy(alpha = alpha) else cyan.copy(alpha = alpha * 0.62f),
                    radius = particle.size.dp.toPx() * (0.72f + frontFactor * 0.42f),
                    center = point
                )
            }
            drawCircle(
                color = cyan.copy(alpha = 0.30f * activeAlpha),
                radius = sphereRadius,
                center = center,
                style = Stroke(width = 1.dp.toPx())
            )
            drawCircle(
                brush = Brush.radialGradient(
                    colors = listOf(ice.copy(alpha = 0.30f), cyan.copy(alpha = 0.10f), Color.Transparent),
                    center = Offset(center.x - sphereRadius * 0.35f, center.y - sphereRadius * 0.43f),
                    radius = sphereRadius * 0.78f
                ),
                radius = sphereRadius,
                center = center
            )
        }

        if (eventStrength > 0.01f) {
            drawCircle(
                color = ice.copy(alpha = (1f - eventStrength) * if (hasAttention) 0.42f else 0.25f),
                radius = sphereRadius * (1.08f + eventStrength * 0.82f),
                center = center,
                style = Stroke(width = (1.2f - eventStrength * 0.5f).dp.toPx())
            )
        }

        for (index in 0 until 16) {
            val angle = ((rotation * 0.75f + index * 22.5f) * PI / 180.0).toFloat()
            val orbitFlattening = if (index % 3 == 0) 0.72f else 0.62f
            val particle = Offset(
                center.x + cos(angle) * orbitRadius,
                center.y + sin(angle) * orbitRadius * orbitFlattening
            )
            val particleAlpha = (0.2f + ((index % 4) * 0.11f) + pulse * 0.12f) * activeAlpha
            drawCircle(cyan.copy(alpha = particleAlpha.coerceAtMost(0.8f)), radius = if (index % 4 == 0) 1.8.dp.toPx() else 1.dp.toPx(), center = particle)
        }

        drawCircle(
            color = ice.copy(alpha = (0.72f + pulse * 0.2f) * activeAlpha),
            radius = 1.7.dp.toPx(),
            center = Offset(center.x - sphereRadius * 0.34f, center.y - sphereRadius * 0.4f)
        )
    }
}

private data class OrbParticleSeed(
    val angle: Float,
    val y: Float,
    val size: Float,
    val phase: Float
)
