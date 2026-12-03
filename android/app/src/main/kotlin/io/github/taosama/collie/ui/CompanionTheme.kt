package io.github.taosama.collie.ui

import androidx.compose.foundation.isSystemInDarkTheme
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Typography
import androidx.compose.material3.darkColorScheme
import androidx.compose.material3.lightColorScheme
import androidx.compose.runtime.Composable
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.text.font.FontWeight

private val LightColors = lightColorScheme(
    primary = Color(0xFF111111),
    onPrimary = Color.White,
    primaryContainer = Color(0xFFEFEFED),
    onPrimaryContainer = Color(0xFF111111),
    secondary = Color(0xFF1D4ED8),
    onSecondary = Color.White,
    background = Color.White,
    onBackground = Color(0xFF111111),
    surface = Color.White,
    onSurface = Color(0xFF111111),
    onSurfaceVariant = Color(0xFF666666),
    surfaceContainerLow = Color(0xFFF7F7F6),
    surfaceContainer = Color(0xFFF7F7F6),
    surfaceContainerHigh = Color(0xFFEFEFED),
    surfaceContainerHighest = Color(0xFFE6E6E4),
    outline = Color(0xFF777777),
    outlineVariant = Color(0xFFE6E6E4),
    tertiary = Color(0xFF13773A),
    tertiaryContainer = Color(0xFFE8F4EC),
    onTertiaryContainer = Color(0xFF13773A),
    error = Color(0xFFB42318),
    errorContainer = Color(0xFFFBE2DF),
    onErrorContainer = Color(0xFF8F1D16),
    inverseSurface = Color(0xFF26262A),
    inverseOnSurface = Color(0xFFECECEE),
    inversePrimary = Color(0xFFECECEE),
)

private val DarkColors = darkColorScheme(
    primary = Color(0xFFECECEE),
    onPrimary = Color(0xFF0B0B0C),
    primaryContainer = Color(0xFF26262A),
    onPrimaryContainer = Color(0xFFECECEE),
    secondary = Color(0xFF9DBCFF),
    onSecondary = Color(0xFF0B0B0C),
    background = Color(0xFF0B0B0C),
    onBackground = Color(0xFFECECEE),
    surface = Color(0xFF0B0B0C),
    onSurface = Color(0xFFECECEE),
    onSurfaceVariant = Color(0xFFAEAEAF),
    surfaceContainerLow = Color(0xFF131315),
    surfaceContainer = Color(0xFF131315),
    surfaceContainerHigh = Color(0xFF1B1B1E),
    surfaceContainerHighest = Color(0xFF26262A),
    outline = Color(0xFF86868A),
    outlineVariant = Color(0xFF26262A),
    tertiary = Color(0xFF8DDBA5),
    tertiaryContainer = Color(0xFF172C20),
    onTertiaryContainer = Color(0xFF8DDBA5),
    error = Color(0xFFFF9C91),
    errorContainer = Color(0xFF381D1C),
    onErrorContainer = Color(0xFFFFB4AA),
    inverseSurface = Color(0xFFECECEE),
    inverseOnSurface = Color(0xFF0B0B0C),
    inversePrimary = Color(0xFF111111),
)

private val CompanionTypography = Typography().run {
    copy(
        headlineMedium = headlineMedium.copy(fontWeight = FontWeight.SemiBold),
        titleMedium = titleMedium.copy(fontWeight = FontWeight.SemiBold),
        titleSmall = titleSmall.copy(fontWeight = FontWeight.SemiBold),
    )
}

@Composable
internal fun companionAttentionColor(): Color =
    if (isSystemInDarkTheme()) Color(0xFFFFB56E) else Color(0xFFA1490A)

@Composable
internal fun CompanionTheme(content: @Composable () -> Unit) {
    MaterialTheme(
        colorScheme = if (isSystemInDarkTheme()) DarkColors else LightColors,
        typography = CompanionTypography,
        content = content,
    )
}
