package dev.linker.android.ui

import android.app.Activity
import android.content.Context
import androidx.activity.ComponentActivity
import androidx.activity.SystemBarStyle
import androidx.activity.enableEdgeToEdge
import androidx.annotation.StringRes
import androidx.compose.foundation.isSystemInDarkTheme
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.ColorScheme
import androidx.compose.material3.LocalContentColor
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Shapes
import androidx.compose.material3.Typography
import androidx.compose.material3.darkColorScheme
import androidx.compose.material3.lightColorScheme
import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.Immutable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.staticCompositionLocalOf
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.compositeOver
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import dev.linker.android.R

// The desktop app's look (web/src/index.css, web/tailwind.config.js,
// docs/appearance.md) as a Material 3 theme: black, white and neutral grey
// with one accent colour, which Linker keeps (GET /v1/status `accent`) so
// the phone follows the same choice as the desktop app and the web UI.

/** The accent colours: light and dark tone, and the second tone (--accent2) of each. */
enum class Accent(
    val id: String,
    val light: Color,
    val light2: Color,
    val dark: Color,
    val dark2: Color,
    @StringRes val label: Int,
) {
    Mist("mist", Color(95, 115, 134), Color(78, 94, 110), Color(152, 174, 198), Color(178, 196, 216), R.string.set_accent_mist),
    Sage("sage", Color(94, 118, 101), Color(77, 97, 83), Color(150, 182, 158), Color(176, 204, 182), R.string.set_accent_sage),
    Mint("mint", Color(83, 119, 116), Color(69, 98, 96), Color(142, 186, 180), Color(170, 206, 200), R.string.set_accent_mint),
    Clay("clay", Color(138, 105, 88), Color(113, 86, 72), Color(212, 170, 148), Color(226, 192, 174), R.string.set_accent_clay),
    // Black and white only: the accent is the text colour.
    Mono("mono", LightFg, LightFg, DarkFg, DarkFg, R.string.set_accent_mono),
    ;

    companion object {
        /** The accent with this id; Mist (the default) for anything else. */
        fun of(id: String?): Accent = entries.firstOrNull { it.id == id } ?: Mist
    }
}

private val LightFg = Color(18, 18, 20)
private val DarkFg = Color(236, 236, 238)

/**
 * The desktop's colour tokens (index.css), one set per theme and accent.
 * Material's colour scheme is built from these; screens use them directly
 * where Material has no matching role (muted text, latency tones, lines).
 */
@Immutable
data class LinkerColors(
    val dark: Boolean,
    /** The accent these colours were made with (Settings → Appearance rings it). */
    val accentChoice: Accent,
    val bg: Color,
    val panel: Color,
    val sidebar: Color,
    val line: Color,
    val fg: Color,
    val muted: Color,
    val soft: Color,
    val good: Color,
    val warn: Color,
    val bad: Color,
    val accent: Color,
    val accent2: Color,
    /** Text on an accent tint: accent2 in light mode, the accent in dark mode. */
    val accentInk: Color,
) {
    /** Text and icons on an accent fill (the desktop's text-bg on bg-accent). */
    val onAccent get() = bg

    /** The accent at [alpha] over the panel, as an opaque colour (bg-accent/15 on a card). */
    fun tint(alpha: Float) = accent.copy(alpha = alpha).compositeOver(panel)

    /** The text colour at [alpha] over the page (bg-fg/6: segment tracks, quiet fills). */
    fun wash(alpha: Float) = fg.copy(alpha = alpha).compositeOver(bg)

    companion object {
        fun of(dark: Boolean, accent: Accent) = if (dark) {
            LinkerColors(
                dark = true,
                accentChoice = accent,
                bg = Color(10, 10, 11), panel = Color(22, 22, 24), sidebar = Color(15, 15, 17), line = Color(40, 40, 44),
                fg = DarkFg, muted = Color(142, 142, 150), soft = Color(90, 90, 98),
                good = Color(132, 186, 150), warn = Color(218, 182, 118), bad = Color(222, 136, 124),
                accent = accent.dark, accent2 = accent.dark2, accentInk = accent.dark,
            )
        } else {
            LinkerColors(
                dark = false,
                accentChoice = accent,
                bg = Color(246, 246, 247), panel = Color.White, sidebar = Color(239, 239, 241), line = Color(226, 226, 230),
                fg = LightFg, muted = Color(113, 113, 122), soft = Color(161, 161, 170),
                good = Color(92, 150, 112), warn = Color(190, 146, 80), bad = Color(192, 98, 88),
                accent = accent.light, accent2 = accent.light2, accentInk = accent.light2,
            )
        }
    }
}

private fun LinkerColors.scheme(): ColorScheme {
    val tint = tint(0.15f)
    val track = wash(if (dark) 0.08f else 0.06f)
    val base = if (dark) darkColorScheme() else lightColorScheme()
    return base.copy(
        primary = accent,
        onPrimary = onAccent,
        primaryContainer = tint,
        onPrimaryContainer = accentInk,
        inversePrimary = accent2,
        secondary = accent2,
        onSecondary = onAccent,
        secondaryContainer = track,
        onSecondaryContainer = fg,
        tertiary = accent2,
        onTertiary = onAccent,
        tertiaryContainer = tint(0.22f),
        onTertiaryContainer = fg,
        background = bg,
        onBackground = fg,
        surface = bg,
        onSurface = fg,
        surfaceVariant = track,
        onSurfaceVariant = muted,
        // No tonal tint: cards are the panel colour, as on the desktop.
        surfaceTint = Color.Transparent,
        inverseSurface = fg,
        inverseOnSurface = bg,
        error = bad,
        onError = onAccent,
        errorContainer = bad.copy(alpha = 0.12f).compositeOver(panel),
        onErrorContainer = bad,
        // Field borders: a little stronger than the hairline so inputs keep 3:1.
        outline = fg.copy(alpha = if (dark) 0.28f else 0.24f).compositeOver(panel),
        outlineVariant = line,
        scrim = Color.Black.copy(alpha = 0.3f),
        surfaceBright = panel,
        surfaceDim = sidebar,
        surfaceContainerLowest = panel,
        surfaceContainerLow = panel,
        surfaceContainer = panel,
        surfaceContainerHigh = panel,
        surfaceContainerHighest = wash(if (dark) 0.12f else 0.08f),
    )
}

// Type: the desktop's hierarchy (24 px page titles, 13 px body, 11 px
// uppercase labels) scaled for a phone held at arm's length, in the
// system font, as the desktop uses the system's. Sizes are in sp, so
// they follow the person's font size.
private val LinkerType = Typography().let { t ->
    t.copy(
        headlineMedium = t.headlineMedium.copy(fontSize = 28.sp, lineHeight = 34.sp, fontWeight = FontWeight.SemiBold, letterSpacing = (-0.4).sp),
        headlineSmall = t.headlineSmall.copy(fontSize = 24.sp, lineHeight = 30.sp, fontWeight = FontWeight.SemiBold, letterSpacing = (-0.3).sp),
        titleLarge = t.titleLarge.copy(fontSize = 20.sp, lineHeight = 26.sp, fontWeight = FontWeight.SemiBold, letterSpacing = (-0.2).sp),
        titleMedium = t.titleMedium.copy(fontSize = 16.sp, lineHeight = 22.sp, fontWeight = FontWeight.SemiBold, letterSpacing = 0.sp),
        titleSmall = t.titleSmall.copy(fontSize = 14.sp, lineHeight = 20.sp, fontWeight = FontWeight.SemiBold, letterSpacing = 0.sp),
        bodyLarge = t.bodyLarge.copy(fontSize = 16.sp, lineHeight = 22.sp, letterSpacing = 0.sp),
        bodyMedium = t.bodyMedium.copy(fontSize = 14.sp, lineHeight = 20.sp, letterSpacing = 0.sp),
        bodySmall = t.bodySmall.copy(fontSize = 13.sp, lineHeight = 18.sp, letterSpacing = 0.sp),
        labelLarge = t.labelLarge.copy(fontSize = 14.sp, lineHeight = 20.sp, fontWeight = FontWeight.Medium, letterSpacing = 0.sp),
        labelMedium = t.labelMedium.copy(fontSize = 12.sp, lineHeight = 16.sp, fontWeight = FontWeight.Medium, letterSpacing = 0.sp),
        labelSmall = t.labelSmall.copy(fontSize = 11.sp, lineHeight = 14.sp, fontWeight = FontWeight.Medium, letterSpacing = 0.1.sp),
    )
}

/** Numbers that change in place (speeds, latency): tabular figures, as the desktop's tabular-nums. */
val Numeric = TextStyle(fontFeatureSettings = "tnum")

// Corners: 16 for cards (rounded-2xl), 10 for buttons and fields
// (rounded-lg, a touch rounder at phone size), 8 for chips' inner parts.
private val LinkerShapes = Shapes(
    extraSmall = RoundedCornerShape(6.dp),
    small = RoundedCornerShape(8.dp),
    medium = RoundedCornerShape(12.dp),
    large = RoundedCornerShape(16.dp),
    extraLarge = RoundedCornerShape(20.dp),
)

val LocalLinkerColors = staticCompositionLocalOf { LinkerColors.of(false, Accent.Mist) }

/** The theme's colour tokens. */
val linkerColors: LinkerColors
    @Composable get() = LocalLinkerColors.current

/** Latency colours: good, warn, bad. */
data class Tones(val good: Color, val warn: Color, val bad: Color)

val LocalTones = staticCompositionLocalOf { Tones(Color(92, 150, 112), Color(190, 146, 80), Color(192, 98, 88)) }

/** Light, dark or the system's: a choice of this phone, as each desktop window keeps its own. */
enum class ThemeMode(val id: String) {
    System("system"), Light("light"), Dark("dark");

    companion object {
        fun of(id: String?) = entries.firstOrNull { it.id == id } ?: System
    }
}

/**
 * Where the phone keeps its look between starts: the theme (a choice of
 * this phone) and the last accent Linker reported, only to paint the right
 * colour before Linker first answers (as the desktop's localStorage does).
 */
object Appearance {
    private fun prefs(c: Context) = c.getSharedPreferences("linker", Context.MODE_PRIVATE)
    fun theme(c: Context) = ThemeMode.of(prefs(c).getString("linker.theme", null))
    fun setTheme(c: Context, m: ThemeMode) = prefs(c).edit().putString("linker.theme", m.id).apply()
    fun cachedAccent(c: Context) = Accent.of(prefs(c).getString("linker.accent", null))
    fun cacheAccent(c: Context, a: Accent) = prefs(c).edit().putString("linker.accent", a.id).apply()
}

@Composable
fun LinkerTheme(accent: Accent = Accent.Mist, mode: ThemeMode = ThemeMode.System, content: @Composable () -> Unit) {
    val dark = when (mode) {
        ThemeMode.System -> isSystemInDarkTheme()
        ThemeMode.Light -> false
        ThemeMode.Dark -> true
    }
    val colors = LinkerColors.of(dark, accent)
    // System bar icons follow the app's theme, which may differ from the system's.
    val activity = LocalContext.current as? Activity
    LaunchedEffect(dark) {
        (activity as? ComponentActivity)?.enableEdgeToEdge(
            statusBarStyle = if (dark) SystemBarStyle.dark(android.graphics.Color.TRANSPARENT)
            else SystemBarStyle.light(android.graphics.Color.TRANSPARENT, android.graphics.Color.TRANSPARENT),
            navigationBarStyle = if (dark) SystemBarStyle.dark(android.graphics.Color.TRANSPARENT)
            else SystemBarStyle.light(android.graphics.Color.TRANSPARENT, android.graphics.Color.TRANSPARENT),
        )
    }
    CompositionLocalProvider(
        LocalLinkerColors provides colors,
        LocalTones provides Tones(colors.good, colors.warn, colors.bad),
    ) {
        MaterialTheme(colorScheme = colors.scheme(), typography = LinkerType, shapes = LinkerShapes) {
            // Text and icons without a colour of their own are the text colour.
            CompositionLocalProvider(LocalContentColor provides colors.fg, content = content)
        }
    }
}
