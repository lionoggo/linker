package dev.linker.android.ui

import android.graphics.ColorMatrix
import android.graphics.ColorMatrixColorFilter
import android.os.Build
import androidx.annotation.DrawableRes
import androidx.compose.animation.core.RepeatMode
import androidx.compose.animation.core.animateFloat
import androidx.compose.animation.core.infiniteRepeatable
import androidx.compose.animation.core.rememberInfiniteTransition
import androidx.compose.animation.core.tween
import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.verticalScroll
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxHeight
import androidx.compose.foundation.layout.offset
import androidx.compose.foundation.layout.BoxWithConstraints
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ColumnScope
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.RowScope
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.selection.selectable
import androidx.compose.foundation.selection.selectableGroup
import androidx.compose.foundation.selection.toggleable
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.Button
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.OutlinedTextFieldDefaults
import androidx.compose.material3.PlainTooltip
import androidx.compose.material3.Surface
import androidx.compose.material3.Switch
import androidx.compose.material3.SwitchDefaults
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.material3.TooltipBox
import androidx.compose.material3.TooltipDefaults
import androidx.compose.material3.rememberTooltipState
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.remember
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.drawBehind
import androidx.compose.ui.draw.scale
import androidx.compose.ui.geometry.CornerRadius
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.asComposeRenderEffect
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.graphics.drawscope.clipRect
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.clearAndSetSemantics
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.customActions
import androidx.compose.ui.semantics.heading
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.rememberTextMeasurer
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.Constraints
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.TextUnit
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import dev.linker.android.Delay
import dev.linker.android.Quality
import dev.linker.android.R
import dev.linker.android.cutMiddle
import dev.linker.android.delayFailure
import dev.linker.android.qualityOf

// The desktop's building blocks (web/src/index.css @layer components,
// web/src/components/ui.tsx and filters.tsx) for Compose: cards, the
// page header, buttons, the segmented control, chips, tags, rows, the
// empty state. Screens use these rather than Material's defaults so the
// phone reads as the same product.

/** Side margin of every page. */
val PageGutter = 16.dp

private val CardShape = RoundedCornerShape(16.dp)
private val ControlShape = RoundedCornerShape(10.dp)

/**
 * A card: the panel colour, 16 dp corners and a hairline ring (the
 * desktop's `.card`, shadow-card). Selected: the accent ring of the item in
 * use (shadow-[0_0_0_1.5px_accent]).
 */
@Composable
fun LinkerCard(
    modifier: Modifier = Modifier,
    selected: Boolean = false,
    color: Color = linkerColors.panel,
    onClick: (() -> Unit)? = null,
    enabled: Boolean = true,
    content: @Composable ColumnScope.() -> Unit,
) {
    val c = linkerColors
    val border = if (selected) BorderStroke(1.5.dp, c.accent) else BorderStroke(1.dp, c.line)
    if (onClick != null) {
        Surface(onClick = onClick, enabled = enabled, shape = CardShape, color = color, border = border, modifier = modifier) {
            Column(content = content)
        }
    } else {
        Surface(shape = CardShape, color = color, border = border, modifier = modifier) { Column(content = content) }
    }
}

/**
 * Draws a row as part of a card made of several list items (a LazyColumn
 * cannot nest its rows in one card): the first item has the card's top
 * corners, the last its bottom ones, and the ring runs down the sides.
 */
fun Modifier.cardItem(first: Boolean, last: Boolean, color: Color, line: Color): Modifier = this
    .clip(
        RoundedCornerShape(
            topStart = if (first) 16.dp else 0.dp, topEnd = if (first) 16.dp else 0.dp,
            bottomStart = if (last) 16.dp else 0.dp, bottomEnd = if (last) 16.dp else 0.dp,
        ),
    )
    .drawBehind {
        val r = 16.dp.toPx()
        val sw = 1.dp.toPx()
        // The rounded rectangle reaches past the open sides, so only the
        // straight edges show there.
        val top = if (first) sw / 2 else -2 * r
        val bottom = if (last) size.height - sw / 2 else size.height + 2 * r
        clipRect {
            drawRoundRect(color, Offset(0f, top), Size(size.width, bottom - top), CornerRadius(r))
            drawRoundRect(line, Offset(sw / 2, top), Size(size.width - sw, bottom - top), CornerRadius(r), style = Stroke(sw))
        }
    }

/** A hairline between rows of a card, inset from its start. */
@Composable
fun RowDivider(start: Dp = 16.dp) {
    HorizontalDivider(Modifier.padding(start = start), thickness = 1.dp, color = linkerColors.line)
}

/** The page's title and what it is for, with its actions at the end (the desktop's PageHeader). */
@Composable
fun PageHeader(
    title: String,
    modifier: Modifier = Modifier,
    subtitle: String? = null,
    onBack: (() -> Unit)? = null,
    actions: @Composable RowScope.() -> Unit = {},
) {
    // A page reached from Settings (Requests) has Back; the system's back does the same.
    onBack?.let { androidx.activity.compose.BackHandler(onBack = it) }
    Row(
        modifier.fillMaxWidth().padding(start = if (onBack != null) 4.dp else PageGutter + 4.dp, end = 8.dp, top = 12.dp, bottom = 8.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        onBack?.let {
            IconButton(onClick = it) {
                Icon(painterResource(R.drawable.lc_arrow_left), contentDescription = stringResource(R.string.close), modifier = Modifier.size(22.dp))
            }
        }
        Column(Modifier.weight(1f)) {
            // 24 sp: the page title is the largest text on a page (ui-standard §2.2).
            Text(
                title,
                style = MaterialTheme.typography.headlineSmall,
                maxLines = 1,
                overflow = TextOverflow.Ellipsis,
                modifier = Modifier.semantics { heading() },
            )
            subtitle?.let { Text(it, style = MaterialTheme.typography.bodySmall, color = linkerColors.muted, maxLines = 2, overflow = TextOverflow.Ellipsis) }
        }
        actions()
    }
}

/** A subpage's title row with Back; the system's back (and predictive back) does the same. */
@Composable
fun SubpageHeader(title: String, onBack: () -> Unit, actions: @Composable RowScope.() -> Unit = {}) {
    androidx.activity.compose.BackHandler(onBack = onBack)
    Row(Modifier.fillMaxWidth().padding(start = 4.dp, end = 8.dp, top = 8.dp, bottom = 4.dp), verticalAlignment = Alignment.CenterVertically) {
        IconButton(onClick = onBack) {
            Icon(painterResource(R.drawable.lc_arrow_left), contentDescription = stringResource(R.string.close), modifier = Modifier.size(22.dp))
        }
        Text(
            title,
            style = MaterialTheme.typography.titleLarge,
            maxLines = 1,
            overflow = TextOverflow.Ellipsis,
            modifier = Modifier.weight(1f).semantics { heading() },
        )
        actions()
    }
}

/** The small uppercase label above a group of settings (the desktop's `.label`). */
@Composable
fun SectionLabel(text: String, modifier: Modifier = Modifier) {
    Text(
        text.uppercase(),
        style = MaterialTheme.typography.labelSmall.copy(fontWeight = FontWeight.SemiBold, letterSpacing = 0.6.sp),
        color = linkerColors.muted,
        modifier = modifier.semantics { heading() },
    )
}

/**
 * The main action (`.btn-primary`): the accent with page-coloured text.
 * 36 dp tall in a 48 dp touch area; large (48 dp) only for the single
 * action of a sheet or an empty state (docs/design/ui-standard.md §5.3).
 */
@Composable
fun PrimaryButton(
    text: String,
    onClick: () -> Unit,
    modifier: Modifier = Modifier,
    enabled: Boolean = true,
    @DrawableRes icon: Int? = null,
    busy: Boolean = false,
    large: Boolean = false,
) {
    val c = linkerColors
    Button(
        onClick = onClick,
        enabled = enabled && !busy,
        shape = ControlShape,
        colors = ButtonDefaults.buttonColors(
            containerColor = c.accent,
            contentColor = c.onAccent,
            disabledContainerColor = c.accent.copy(alpha = 0.5f),
            disabledContentColor = c.onAccent.copy(alpha = 0.85f),
        ),
        contentPadding = PaddingValues(horizontal = 16.dp, vertical = 6.dp),
        modifier = modifier.heightIn(min = if (large) 48.dp else 36.dp),
    ) { ButtonContent(text, icon, busy, c.onAccent) }
}

/** A secondary action (`.btn-ghost`): a bordered panel button. */
@Composable
fun GhostButton(
    text: String,
    onClick: () -> Unit,
    modifier: Modifier = Modifier,
    enabled: Boolean = true,
    @DrawableRes icon: Int? = null,
    busy: Boolean = false,
    large: Boolean = false,
    tone: Color = linkerColors.fg,
) {
    val c = linkerColors
    OutlinedButton(
        onClick = onClick,
        enabled = enabled && !busy,
        shape = ControlShape,
        border = BorderStroke(1.dp, c.line),
        colors = ButtonDefaults.outlinedButtonColors(containerColor = c.panel, contentColor = tone, disabledContentColor = tone.copy(alpha = 0.45f)),
        contentPadding = PaddingValues(horizontal = 14.dp, vertical = 6.dp),
        modifier = modifier.heightIn(min = if (large) 48.dp else 36.dp),
    ) { ButtonContent(text, icon, busy, tone) }
}

@Composable
private fun ButtonContent(text: String, @DrawableRes icon: Int?, busy: Boolean, tone: Color) {
    if (busy) {
        CircularProgressIndicator(Modifier.size(16.dp), strokeWidth = 2.dp, color = tone)
        Spacer(Modifier.width(8.dp))
    } else if (icon != null) {
        Icon(painterResource(icon), contentDescription = null, modifier = Modifier.size(16.dp))
        Spacer(Modifier.width(6.dp))
    }
    Text(text, style = MaterialTheme.typography.labelLarge, maxLines = 1, overflow = TextOverflow.Ellipsis)
}

/** A link-like action (the desktop's text-accent2 buttons: Change, All, Clear). */
@Composable
fun LinkButton(text: String, onClick: () -> Unit, modifier: Modifier = Modifier, enabled: Boolean = true, chevron: Boolean = false) {
    TextButton(
        onClick = onClick,
        enabled = enabled,
        modifier = modifier,
        shape = ControlShape,
        contentPadding = PaddingValues(horizontal = 10.dp, vertical = 4.dp),
        colors = ButtonDefaults.textButtonColors(contentColor = linkerColors.accent2),
    ) {
        Text(text, style = MaterialTheme.typography.labelLarge)
        if (chevron) Icon(painterResource(R.drawable.lc_chevron_right), contentDescription = null, modifier = Modifier.size(16.dp))
    }
}

/**
 * The desktop's segmented control: a quiet track, the chosen option a
 * raised panel that slides to the new choice (the desktop's selection
 * slide, 260 ms; instant when the system's animations are off). Screen
 * readers hear a group of selectable tabs; a choice ticks the haptics.
 */
@Composable
fun <T> Segmented(
    options: List<Pair<T, String>>,
    selected: T,
    onSelect: (T) -> Unit,
    modifier: Modifier = Modifier,
    enabled: Boolean = true,
) {
    val c = linkerColors
    val haptic = rememberHaptic()
    val index = options.indexOfFirst { it.first == selected }.coerceAtLeast(0)
    val slide by androidx.compose.animation.core.animateFloatAsState(
        index.toFloat(),
        androidx.compose.animation.core.tween(260, easing = androidx.compose.animation.core.CubicBezierEasing(0.22f, 1f, 0.36f, 1f)),
        label = "segment",
    )
    val n = options.size.coerceAtLeast(1)
    Box(
        modifier.fillMaxWidth().background(c.wash(if (c.dark) 0.08f else 0.06f), ControlShape).padding(3.dp)
            // The thumb, drawn under the labels where the choice slides to.
            .drawBehind {
                val gap = 3.dp.toPx()
                val w = (size.width - gap * (n - 1)) / n
                val r = CornerRadius(8.dp.toPx())
                val at = Offset((w + gap) * slide, 0f)
                drawRoundRect(c.panel, at, Size(w, size.height), r)
                val sw = 1.dp.toPx()
                drawRoundRect(c.line, at + Offset(sw / 2, sw / 2), Size(w - sw, size.height - sw), r, style = Stroke(sw))
            },
    ) {
        Row(Modifier.fillMaxWidth().selectableGroup(), horizontalArrangement = Arrangement.spacedBy(3.dp)) {
            for ((value, label) in options) {
                val on = value == selected
                Box(
                    Modifier.weight(1f).heightIn(min = 36.dp)
                        .clip(RoundedCornerShape(8.dp))
                        .selectable(selected = on, enabled = enabled, role = Role.Tab, onClick = {
                            if (!on) {
                                haptic()
                                onSelect(value)
                            }
                        })
                        .padding(horizontal = 6.dp, vertical = 7.dp),
                    contentAlignment = Alignment.Center,
                ) {
                    Text(
                        label,
                        style = MaterialTheme.typography.labelLarge,
                        color = (if (on) c.fg else c.muted).copy(alpha = if (enabled) 1f else 0.5f),
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                        textAlign = TextAlign.Center,
                    )
                }
            }
        }
    }
}

/**
 * A light haptic tick for a choice that takes effect (a mode, a line, a
 * route, Turn on): the system's confirm feedback, which follows the
 * person's touch-feedback setting.
 */
@Composable
fun rememberHaptic(): () -> Unit {
    val view = androidx.compose.ui.platform.LocalView.current
    return remember(view) {
        {
            view.performHapticFeedback(
                if (Build.VERSION.SDK_INT >= 30) android.view.HapticFeedbackConstants.CONFIRM else android.view.HapticFeedbackConstants.VIRTUAL_KEY,
            )
        }
    }
}

/** A filter chip (the desktop's chipClass): bordered, the chosen one in an accent tint. */
@Composable
fun FilterPill(label: String, selected: Boolean, onClick: () -> Unit, modifier: Modifier = Modifier, count: Int? = null) {
    val c = linkerColors
    Row(
        modifier.heightIn(min = 34.dp)
            .clip(CircleShape)
            .background(if (selected) c.accent.copy(alpha = 0.12f) else Color.Transparent)
            .border(1.dp, if (selected) c.accent else c.line, CircleShape)
            .selectable(selected = selected, role = Role.Tab, onClick = onClick)
            .padding(horizontal = 14.dp),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(6.dp),
    ) {
        Text(
            label,
            style = MaterialTheme.typography.labelLarge.copy(fontWeight = if (selected) FontWeight.Medium else FontWeight.Normal),
            color = if (selected) c.fg else c.muted,
            maxLines = 1,
        )
        count?.let { Text(it.toString(), style = MaterialTheme.typography.labelMedium.merge(Numeric), color = c.muted) }
    }
}

/** A small tinted label: a group's kind, a rule's source, a score. */
@Composable
internal fun Tag(text: String, tone: Color) {
    Text(
        text,
        style = MaterialTheme.typography.labelSmall,
        color = tone,
        maxLines = 1,
        modifier = Modifier.background(tone.copy(alpha = 0.12f), RoundedCornerShape(6.dp)).padding(horizontal = 7.dp, vertical = 2.dp),
    )
}

/** The tag of the line in use (the desktop's CurrentTag): accent fill, page-coloured text. */
@Composable
fun CurrentTag(text: String) {
    val c = linkerColors
    Text(
        text,
        style = MaterialTheme.typography.labelSmall,
        color = c.onAccent,
        maxLines = 1,
        modifier = Modifier.background(c.accent, CircleShape).padding(horizontal = 8.dp, vertical = 2.dp),
    )
}

/** The round check of the chosen item (the desktop's accent dot with a check). */
@Composable
fun ChosenCheck() {
    val c = linkerColors
    Box(Modifier.size(22.dp).background(c.accent, CircleShape), contentAlignment = Alignment.Center) {
        Icon(painterResource(R.drawable.lc_check), contentDescription = null, tint = c.onAccent, modifier = Modifier.size(14.dp))
    }
}

/** An icon in a soft circle, at the start of a card (Auto, a group, a way to add lines). */
@Composable
fun IconBadge(@DrawableRes icon: Int, tint: Color = linkerColors.accent, size: Dp = 40.dp) {
    Box(Modifier.size(size).background(linkerColors.soft.copy(alpha = 0.22f), CircleShape), contentAlignment = Alignment.Center) {
        Icon(painterResource(icon), contentDescription = null, tint = tint, modifier = Modifier.size(size * 0.48f))
    }
}

/** The state dot before "Connected": green and breathing when on, amber when paused, grey when off. */
@Composable
fun StatusDot(color: Color, pulse: Boolean) {
    // No ping when the system's animations are off (reduced motion).
    val context = androidx.compose.ui.platform.LocalContext.current
    val motion = remember {
        android.provider.Settings.Global.getFloat(context.contentResolver, android.provider.Settings.Global.ANIMATOR_DURATION_SCALE, 1f) > 0f
    }
    Box(Modifier.size(18.dp), contentAlignment = Alignment.Center) {
        if (pulse && motion) {
            val t = rememberInfiniteTransition(label = "ping")
            val p by t.animateFloat(0f, 1f, infiniteRepeatable(tween(1600), RepeatMode.Restart), label = "ping")
            Box(Modifier.size(10.dp).scale(1f + p * 0.9f).background(color.copy(alpha = 0.4f * (1f - p)), CircleShape))
        }
        Box(Modifier.size(10.dp).background(color, CircleShape))
    }
}

/**
 * A flag, quietened as the desktop's (.flag: saturate 0.42), so it sits in
 * the grey interface. Android 12+ can filter it; older ones show it as is.
 */
@Composable
fun Flag(emoji: String, size: TextUnit = 24.sp, modifier: Modifier = Modifier) {
    val dark = linkerColors.dark
    val quiet = if (Build.VERSION.SDK_INT >= 31) {
        Modifier.graphicsLayer {
            val m = ColorMatrix().apply { setSaturation(0.42f) }
            val b = if (dark) 0.92f else 1.04f
            m.postConcat(ColorMatrix(floatArrayOf(b, 0f, 0f, 0f, 0f, 0f, b, 0f, 0f, 0f, 0f, 0f, b, 0f, 0f, 0f, 0f, 0f, 1f, 0f)))
            renderEffect = android.graphics.RenderEffect.createColorFilterEffect(ColorMatrixColorFilter(m)).asComposeRenderEffect()
        }
    } else {
        Modifier
    }
    Text(emoji, fontSize = size, modifier = modifier.then(quiet).clearAndSetSemantics {})
}

/** The latency bars of the Lines page (three, coloured by quality). */
@Composable
fun SignalBars(d: Delay?) {
    val c = linkerColors
    val q = qualityOf(d)
    val n = when (q) {
        Quality.Great -> 3; Quality.Ok -> 2; Quality.Slow -> 1; else -> 0
    }
    val tone = when (q) {
        Quality.Great -> c.good; Quality.Ok -> c.warn; else -> c.bad
    }
    Row(horizontalArrangement = Arrangement.spacedBy(3.dp), verticalAlignment = Alignment.Bottom, modifier = Modifier.clearAndSetSemantics {}) {
        for (i in 1..3) {
            Box(Modifier.width(4.dp).height((5 + i * 4).dp).background(if (i <= n) tone else c.fg.copy(alpha = 0.15f), CircleShape))
        }
    }
}

/** An empty or failed state, as the desktop's Empty: an icon, a title, a line, an action. */
@Composable
fun EmptyState(@DrawableRes icon: Int, title: String, modifier: Modifier = Modifier, body: String? = null, action: (@Composable () -> Unit)? = null) {
    val c = linkerColors
    LinkerCard(modifier.fillMaxWidth()) {
        Column(
            Modifier.fillMaxWidth().padding(horizontal = 24.dp, vertical = 36.dp),
            horizontalAlignment = Alignment.CenterHorizontally,
            verticalArrangement = Arrangement.spacedBy(10.dp),
        ) {
            Icon(painterResource(icon), contentDescription = null, tint = c.muted, modifier = Modifier.size(28.dp))
            Text(title, style = MaterialTheme.typography.titleSmall, textAlign = TextAlign.Center)
            body?.let { Text(it, style = MaterialTheme.typography.bodySmall, color = c.muted, textAlign = TextAlign.Center) }
            action?.invoke()
        }
    }
}

/** What went wrong, in a card with the desktop's red edge (its error toast). */
@Composable
fun ErrorNote(text: String, modifier: Modifier = Modifier) {
    val c = linkerColors
    LinkerCard(modifier.fillMaxWidth()) {
        Row(Modifier.drawBehind { drawRect(c.bad, size = Size(3.dp.toPx(), size.height)) }.padding(horizontal = 16.dp, vertical = 12.dp)) {
            Text(text, style = MaterialTheme.typography.bodyMedium, color = c.bad)
        }
    }
}

/** A row in a settings card that opens a page: title, a line under it, a chevron. */
@Composable
fun NavRow(title: String, subtitle: String? = null, @DrawableRes icon: Int? = null, trailing: (@Composable () -> Unit)? = null, onClick: () -> Unit) {
    val c = linkerColors
    Row(
        Modifier.fillMaxWidth().heightIn(min = 56.dp).clickable(onClick = onClick).padding(horizontal = 16.dp, vertical = 12.dp),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(14.dp),
    ) {
        icon?.let { Icon(painterResource(it), contentDescription = null, tint = c.muted, modifier = Modifier.size(20.dp)) }
        Column(Modifier.weight(1f)) {
            Text(title, style = MaterialTheme.typography.bodyLarge)
            subtitle?.let { Text(it, style = MaterialTheme.typography.bodySmall, color = c.muted) }
        }
        trailing?.invoke()
        Icon(painterResource(R.drawable.lc_chevron_right), contentDescription = null, tint = c.soft, modifier = Modifier.size(18.dp))
    }
}

/** The desktop's switch: accent2 when on, a quiet grey track when off, a white knob. */
@Composable
fun LinkerSwitch(checked: Boolean, onCheckedChange: ((Boolean) -> Unit)?, enabled: Boolean = true) {
    val c = linkerColors
    Switch(
        checked = checked,
        onCheckedChange = onCheckedChange,
        enabled = enabled,
        colors = SwitchDefaults.colors(
            checkedTrackColor = c.accent2,
            checkedThumbColor = Color.White,
            checkedBorderColor = Color.Transparent,
            uncheckedTrackColor = c.fg.copy(alpha = 0.15f),
            uncheckedThumbColor = Color.White,
            uncheckedBorderColor = Color.Transparent,
        ),
    )
}

/** A setting that is on or off: the whole row toggles it (one element for TalkBack). */
@Composable
fun SwitchRow(title: String, hint: String?, checked: Boolean, onChange: (Boolean) -> Unit, enabled: Boolean = true) {
    Row(
        Modifier.fillMaxWidth().toggleable(value = checked, enabled = enabled, role = Role.Switch, onValueChange = onChange)
            .padding(horizontal = 16.dp, vertical = 12.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Column(Modifier.weight(1f)) {
            Text(title, style = MaterialTheme.typography.bodyLarge)
            hint?.let { Text(it, style = MaterialTheme.typography.bodySmall, color = linkerColors.muted) }
        }
        Spacer(Modifier.width(12.dp))
        LinkerSwitch(checked, null, enabled)
    }
}

/** An icon button in a header; a long press shows what it does, TalkBack reads it. */
@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun IconAction(description: String, @DrawableRes icon: Int, enabled: Boolean = true, onClick: () -> Unit, content: (@Composable () -> Unit)? = null) {
    TooltipBox(
        positionProvider = TooltipDefaults.rememberPlainTooltipPositionProvider(),
        tooltip = { PlainTooltip { Text(description) } },
        state = rememberTooltipState(),
    ) {
        IconButton(onClick = onClick, enabled = enabled, modifier = Modifier.semantics { contentDescription = description }) {
            content?.invoke() ?: Icon(painterResource(icon), contentDescription = null, modifier = Modifier.size(22.dp))
        }
    }
}

/** A text field in the desktop's style: panel fill, hairline border, accent when focused. */
@Composable
fun LinkerTextField(
    value: String,
    onValueChange: (String) -> Unit,
    modifier: Modifier = Modifier,
    label: String? = null,
    placeholder: String? = null,
    singleLine: Boolean = true,
    leadingIcon: (@Composable () -> Unit)? = null,
    trailingIcon: (@Composable () -> Unit)? = null,
    keyboardOptions: androidx.compose.foundation.text.KeyboardOptions = androidx.compose.foundation.text.KeyboardOptions.Default,
    keyboardActions: androidx.compose.foundation.text.KeyboardActions = androidx.compose.foundation.text.KeyboardActions.Default,
    textStyle: TextStyle = MaterialTheme.typography.bodyLarge,
) {
    val c = linkerColors
    OutlinedTextField(
        value = value,
        onValueChange = onValueChange,
        modifier = modifier,
        label = label?.let { { Text(it) } },
        placeholder = placeholder?.let { { Text(it, color = c.muted.copy(alpha = 0.8f)) } },
        singleLine = singleLine,
        leadingIcon = leadingIcon,
        trailingIcon = trailingIcon,
        keyboardOptions = keyboardOptions,
        keyboardActions = keyboardActions,
        textStyle = textStyle,
        shape = ControlShape,
        colors = OutlinedTextFieldDefaults.colors(
            focusedContainerColor = c.panel,
            unfocusedContainerColor = c.panel,
            focusedBorderColor = c.accent,
            unfocusedBorderColor = MaterialTheme.colorScheme.outline,
            focusedLabelColor = c.accentInk,
            unfocusedLabelColor = c.muted,
            cursorColor = c.accent,
            focusedLeadingIconColor = c.muted,
            unfocusedLeadingIconColor = c.muted,
            focusedTrailingIconColor = c.muted,
            unfocusedTrailingIconColor = c.muted,
        ),
    )
}

/**
 * A dialog in the desktop's style (its Modal): the panel, a title, the
 * content, then Cancel and the main action.
 */
@Composable
fun LinkerDialog(
    onDismiss: () -> Unit,
    title: String?,
    confirm: String,
    onConfirm: () -> Unit,
    confirmEnabled: Boolean = true,
    dismiss: String? = stringResource(R.string.cancel),
    destructive: Boolean = false,
    content: @Composable () -> Unit,
) {
    val c = linkerColors
    AlertDialog(
        onDismissRequest = onDismiss,
        containerColor = c.panel,
        shape = RoundedCornerShape(20.dp),
        tonalElevation = 0.dp,
        title = title?.let { { Text(it, style = MaterialTheme.typography.titleLarge) } },
        text = content,
        confirmButton = {
            if (destructive) {
                TextButton(onClick = onConfirm, enabled = confirmEnabled, colors = ButtonDefaults.textButtonColors(contentColor = c.bad)) {
                    Text(confirm, style = MaterialTheme.typography.labelLarge)
                }
            } else {
                PrimaryButton(confirm, onConfirm, enabled = confirmEnabled)
            }
        },
        dismissButton = dismiss?.let {
            { TextButton(onClick = onDismiss, colors = ButtonDefaults.textButtonColors(contentColor = c.muted)) { Text(it, style = MaterialTheme.typography.labelLarge) } }
        },
    )
}

/** A line's latency, in the desktop's colours and tabular figures; "not tested", or "timed out" and the like ([DelayCause] says why). */
@Composable
internal fun DelayText(d: Delay?, colored: Boolean = true) {
    // Next to signal bars the bars carry the colour and the number stays
    // neutral (docs/design/ui-standard.md, Latency).
    val c = linkerColors
    val style = MaterialTheme.typography.bodySmall.merge(Numeric)
    when {
        d == null -> Text(stringResource(R.string.lines_not_tested), style = style, color = c.muted.copy(alpha = 0.8f))
        d.error != null -> Text(stringResource(delayFailure(d)!!.label), style = style, color = c.bad)
        d.ms != null -> Text(
            stringResource(R.string.latency_ms, d.ms.toString()),
            style = style.copy(fontWeight = FontWeight.Medium),
            color = when {
                !colored -> c.muted
                d.ms < 200 -> c.good; d.ms < 500 -> c.warn; else -> c.bad
            },
        )
    }
}

/** Why a line failed its latency test, on a line of its own; nothing when it did not or "timed out" says it all. */
@Composable
internal fun DelayCause(d: Delay?) {
    val f = delayFailure(d) ?: return
    val style = MaterialTheme.typography.bodySmall
    f.cause?.let { Text(stringResource(it), style = style, color = linkerColors.bad) }
    f.raw?.let { Text(it, style = style, color = linkerColors.bad, maxLines = 2, overflow = TextOverflow.Ellipsis) }
}

/**
 * Pull to refresh, as Android lists do: the indicator in the panel colour
 * with the accent, over the list. What a pull does is the page's own
 * refresh (Lines: test the lines shown; Apps and Requests: read again).
 */
@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun Refreshable(refreshing: Boolean, onRefresh: () -> Unit, modifier: Modifier = Modifier, content: @Composable androidx.compose.foundation.layout.BoxScope.() -> Unit) {
    val c = linkerColors
    val state = androidx.compose.material3.pulltorefresh.rememberPullToRefreshState()
    androidx.compose.material3.pulltorefresh.PullToRefreshBox(
        isRefreshing = refreshing,
        onRefresh = onRefresh,
        modifier = modifier,
        state = state,
        indicator = {
            androidx.compose.material3.pulltorefresh.PullToRefreshDefaults.Indicator(
                state = state,
                isRefreshing = refreshing,
                modifier = Modifier.align(Alignment.TopCenter),
                containerColor = c.panel,
                color = c.accent,
            )
        },
        content = content,
    )
}

/** An action a row reveals when swiped: its words, icon and colour. */
data class SwipeAction(val label: String, @DrawableRes val icon: Int, val tone: Color, val run: () -> Unit)

/**
 * A row with swipe actions, as Android lists have them (the desktop's
 * hover actions): swiping right runs [start], left runs [end], and the row
 * springs back. TalkBack offers the same actions by name.
 */
@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun SwipeRow(start: SwipeAction? = null, end: SwipeAction? = null, content: @Composable () -> Unit) {
    val haptic = rememberHaptic()
    val state = androidx.compose.material3.rememberSwipeToDismissBoxState(
        confirmValueChange = { v ->
            when (v) {
                androidx.compose.material3.SwipeToDismissBoxValue.StartToEnd -> start?.let { haptic(); it.run() }
                androidx.compose.material3.SwipeToDismissBoxValue.EndToStart -> end?.let { haptic(); it.run() }
                else -> {}
            }
            false // never dismissed: the row stays and springs back
        },
        positionalThreshold = { it * 0.35f },
    )
    androidx.compose.material3.SwipeToDismissBox(
        state = state,
        enableDismissFromStartToEnd = start != null,
        enableDismissFromEndToStart = end != null,
        modifier = Modifier.semantics {
            customActions = listOfNotNull(start, end).map { a ->
                androidx.compose.ui.semantics.CustomAccessibilityAction(a.label) { a.run(); true }
            }
        },
        backgroundContent = {
            val toStart = state.dismissDirection == androidx.compose.material3.SwipeToDismissBoxValue.EndToStart
            val a = if (toStart) end else start
            if (a != null && state.dismissDirection != androidx.compose.material3.SwipeToDismissBoxValue.Settled) {
                Row(
                    Modifier.fillMaxSize().background(a.tone.copy(alpha = 0.14f)).padding(horizontal = 20.dp),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = if (toStart) Arrangement.End else Arrangement.Start,
                ) {
                    Icon(painterResource(a.icon), contentDescription = null, tint = a.tone, modifier = Modifier.size(18.dp))
                    Spacer(Modifier.width(8.dp))
                    Text(a.label, style = MaterialTheme.typography.labelLarge, color = a.tone)
                }
            }
        },
    ) {
        // The row keeps its own background, so the action shows only where it moved.
        Box(Modifier.background(linkerColors.panel)) { content() }
    }
}

/**
 * A task in a bottom sheet (the desktop's dialog on a phone, ui-standard
 * §5.2): a title, the content, and its one action full width. Swiping it
 * down, Back or the scrim cancels; an alert dialog is kept for confirming
 * something destructive.
 */
@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun LinkerSheet(
    onDismiss: () -> Unit,
    title: String?,
    action: String? = null,
    onAction: () -> Unit = {},
    actionEnabled: Boolean = true,
    content: @Composable ColumnScope.() -> Unit,
) {
    val c = linkerColors
    androidx.compose.material3.ModalBottomSheet(
        onDismissRequest = onDismiss,
        sheetState = androidx.compose.material3.rememberModalBottomSheetState(skipPartiallyExpanded = true),
        containerColor = c.panel,
        tonalElevation = 0.dp,
    ) {
        Column(
            Modifier.fillMaxWidth().imePadding().verticalScroll(rememberScrollState()).padding(start = 24.dp, end = 24.dp, bottom = 24.dp),
            verticalArrangement = Arrangement.spacedBy(14.dp),
        ) {
            title?.let { Text(it, style = MaterialTheme.typography.titleLarge, modifier = Modifier.semantics { heading() }) }
            content()
            action?.let { PrimaryButton(it, onAction, Modifier.fillMaxWidth().padding(top = 4.dp), enabled = actionEnabled, large = true) }
        }
    }
}

/**
 * Text on at most [maxLines] lines that loses its middle, not its end, when
 * it is longer. (Compose's own middle ellipsis works on one line only.)
 * Screen readers read all of it.
 */
@Composable
fun MiddleCutText(text: String, style: TextStyle, color: Color, maxLines: Int, modifier: Modifier = Modifier) {
    val measurer = rememberTextMeasurer()
    BoxWithConstraints(modifier) {
        val width = constraints.maxWidth
        val shown = remember(text, style, maxLines, width, measurer) {
            cutMiddle(text) { !measurer.measure(it, style, maxLines = maxLines, constraints = Constraints(maxWidth = width)).hasVisualOverflow }
        }
        Text(
            shown,
            style = style,
            color = color,
            maxLines = maxLines,
            modifier = if (shown == text) Modifier else Modifier.semantics { contentDescription = text },
        )
    }
}
