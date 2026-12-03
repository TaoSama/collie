package io.github.taosama.collie.ui

import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Surface
import androidx.compose.runtime.Composable
import androidx.compose.ui.Modifier
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.graphics.StrokeCap
import androidx.compose.ui.platform.LocalLayoutDirection
import androidx.compose.ui.unit.LayoutDirection
import androidx.compose.ui.unit.dp

internal val PagePadding = 20.dp
internal val CompanionControlShape = RoundedCornerShape(10.dp)

@Composable
internal fun CompanionCard(content: @Composable () -> Unit) {
    val colors = MaterialTheme.colorScheme
    Surface(
        modifier = Modifier.fillMaxWidth(),
        shape = RoundedCornerShape(14.dp),
        color = colors.surfaceContainerLow,
        contentColor = colors.onSurface,
        border = BorderStroke(1.dp, colors.outlineVariant),
        content = content,
    )
}

@Composable
internal fun CompanionDivider(modifier: Modifier = Modifier) {
    HorizontalDivider(modifier, thickness = 1.dp, color = MaterialTheme.colorScheme.outlineVariant)
}

@Composable
internal fun DisclosureChevron() {
    val color = MaterialTheme.colorScheme.onSurfaceVariant
    val rtl = LocalLayoutDirection.current == LayoutDirection.Rtl
    Canvas(Modifier.size(12.dp)) {
        val fromX = size.width * if (rtl) 0.65f else 0.35f
        val toX = size.width - fromX
        val middle = Offset(toX, center.y)
        val stroke = 1.25.dp.toPx()
        drawLine(color, Offset(fromX, size.height * 0.2f), middle, stroke, StrokeCap.Round)
        drawLine(color, middle, Offset(fromX, size.height * 0.8f), stroke, StrokeCap.Round)
    }
}
