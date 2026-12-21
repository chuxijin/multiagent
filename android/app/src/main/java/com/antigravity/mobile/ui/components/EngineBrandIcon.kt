package com.antigravity.mobile.ui.components

import androidx.annotation.DrawableRes
import androidx.compose.foundation.Image
import androidx.compose.runtime.Composable
import androidx.compose.ui.Modifier
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.res.painterResource
import com.antigravity.mobile.R

@Composable
fun EngineBrandIcon(engine: String, modifier: Modifier = Modifier) {
    @DrawableRes val resource = when (engine.lowercase()) {
        "codex" -> R.drawable.engine_codex
        "opencode" -> R.drawable.engine_opencode
        else -> R.drawable.engine_antigravity
    }
    Image(
        painter = painterResource(resource),
        contentDescription = null,
        modifier = modifier,
        contentScale = ContentScale.Fit
    )
}
