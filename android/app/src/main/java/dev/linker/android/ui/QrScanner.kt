package dev.linker.android.ui

import android.Manifest
import android.app.Activity
import android.content.Intent
import android.content.pm.PackageManager
import android.net.Uri
import android.provider.Settings
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.camera.core.CameraSelector
import androidx.camera.core.ImageAnalysis
import androidx.camera.core.ImageProxy
import androidx.camera.core.Preview
import androidx.camera.lifecycle.ProcessCameraProvider
import androidx.camera.view.PreviewView
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.safeDrawingPadding
import androidx.compose.foundation.layout.size
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.geometry.CornerRadius
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.unit.dp
import androidx.compose.ui.viewinterop.AndroidView
import androidx.compose.ui.window.Dialog
import androidx.compose.ui.window.DialogProperties
import androidx.core.content.ContextCompat
import androidx.lifecycle.compose.LocalLifecycleOwner
import com.google.zxing.BarcodeFormat
import com.google.zxing.BinaryBitmap
import com.google.zxing.DecodeHintType
import com.google.zxing.MultiFormatReader
import com.google.zxing.NotFoundException
import com.google.zxing.PlanarYUVLuminanceSource
import com.google.zxing.common.HybridBinarizer
import dev.linker.android.R
import java.util.concurrent.Executors
import java.util.concurrent.atomic.AtomicBoolean

// Scanning a QR code to add lines: CameraX shows the camera and hands
// frames to ZXing's decoder, all on the phone (no Google Play services, no
// network). The camera permission is asked for when people tap Scan.

/**
 * The full-screen scanner. [onResult] gets the first QR code's text once;
 * the caller decides what it is (classifyScan).
 */
@Composable
fun QrScannerDialog(onDismiss: () -> Unit, onResult: (String) -> Unit) {
    val context = LocalContext.current
    val hasCamera = remember { context.packageManager.hasSystemFeature(PackageManager.FEATURE_CAMERA_ANY) }
    var granted by remember {
        mutableStateOf(ContextCompat.checkSelfPermission(context, Manifest.permission.CAMERA) == PackageManager.PERMISSION_GRANTED)
    }
    // Asked and refused for good: only the system's settings can allow it now.
    var blocked by remember { mutableStateOf(false) }
    val ask = rememberLauncherForActivityResult(ActivityResultContracts.RequestPermission()) { ok ->
        granted = ok
        val activity = context as? Activity
        blocked = !ok && activity != null && !activity.shouldShowRequestPermissionRationale(Manifest.permission.CAMERA)
    }
    LaunchedEffect(Unit) { if (hasCamera && !granted) ask.launch(Manifest.permission.CAMERA) }

    Dialog(onDismissRequest = onDismiss, properties = DialogProperties(usePlatformDefaultWidth = false, decorFitsSystemWindows = false)) {
        Box(Modifier.fillMaxSize().background(Color.Black)) {
            if (hasCamera && granted) {
                CameraPreview(onResult)
                Viewfinder()
            }
            Column(Modifier.fillMaxSize().safeDrawingPadding()) {
                Row(Modifier.fillMaxWidth().padding(4.dp), verticalAlignment = Alignment.CenterVertically) {
                    IconButton(onClick = onDismiss) {
                        Icon(painterResource(R.drawable.lc_x), contentDescription = stringResource(R.string.close), tint = Color.White)
                    }
                    Text(stringResource(R.string.scan_qr), style = MaterialTheme.typography.titleMedium, color = Color.White)
                }
                Box(Modifier.weight(1f).fillMaxWidth(), contentAlignment = Alignment.Center) {
                    if (!hasCamera || !granted) {
                        Column(
                            Modifier.padding(32.dp),
                            horizontalAlignment = Alignment.CenterHorizontally,
                            verticalArrangement = Arrangement.spacedBy(16.dp),
                        ) {
                            Icon(painterResource(R.drawable.lc_camera), contentDescription = null, tint = Color.White.copy(alpha = 0.7f), modifier = Modifier.size(32.dp))
                            Text(
                                stringResource(if (hasCamera) R.string.scan_camera_needed else R.string.scan_no_camera),
                                style = MaterialTheme.typography.bodyMedium,
                                color = Color.White,
                                textAlign = TextAlign.Center,
                            )
                            if (hasCamera) {
                                PrimaryButton(
                                    stringResource(if (blocked) R.string.scan_open_settings else R.string.scan_allow),
                                    onClick = {
                                        if (blocked) {
                                            runCatching {
                                                context.startActivity(Intent(Settings.ACTION_APPLICATION_DETAILS_SETTINGS, Uri.fromParts("package", context.packageName, null)))
                                            }
                                        } else {
                                            ask.launch(Manifest.permission.CAMERA)
                                        }
                                    },
                                )
                            }
                        }
                    }
                }
                if (hasCamera && granted) {
                    Text(
                        stringResource(R.string.scan_hint),
                        style = MaterialTheme.typography.bodyMedium,
                        color = Color.White,
                        textAlign = TextAlign.Center,
                        modifier = Modifier.fillMaxWidth().padding(horizontal = 32.dp, vertical = 32.dp),
                    )
                }
            }
        }
    }
}

/** The square people aim at; the rest of the picture is dimmed. */
@Composable
private fun Viewfinder() {
    Canvas(Modifier.fillMaxSize()) {
        val side = size.minDimension * 0.68f
        val topLeft = Offset((size.width - side) / 2, (size.height - side) / 2 - size.height * 0.04f)
        val r = CornerRadius(24.dp.toPx())
        drawRect(Color.Black.copy(alpha = 0.45f), size = Size(size.width, topLeft.y))
        drawRect(Color.Black.copy(alpha = 0.45f), Offset(0f, topLeft.y + side), Size(size.width, size.height - topLeft.y - side))
        drawRect(Color.Black.copy(alpha = 0.45f), Offset(0f, topLeft.y), Size(topLeft.x, side))
        drawRect(Color.Black.copy(alpha = 0.45f), Offset(topLeft.x + side, topLeft.y), Size(size.width - topLeft.x - side, side))
        drawRoundRect(Color.White.copy(alpha = 0.9f), topLeft, Size(side, side), r, style = Stroke(2.dp.toPx()))
    }
}

@Composable
private fun CameraPreview(onResult: (String) -> Unit) {
    val context = LocalContext.current
    val owner = LocalLifecycleOwner.current
    val view = remember { PreviewView(context).apply { scaleType = PreviewView.ScaleType.FILL_CENTER } }
    val done = remember { AtomicBoolean(false) }
    val analysis = remember { Executors.newSingleThreadExecutor() }
    DisposableEffect(owner) {
        val future = ProcessCameraProvider.getInstance(context)
        var provider: ProcessCameraProvider? = null
        future.addListener({
            val p = runCatching { future.get() }.getOrNull() ?: return@addListener
            provider = p
            val preview = Preview.Builder().build().also { it.setSurfaceProvider(view.surfaceProvider) }
            val frames = ImageAnalysis.Builder()
                .setBackpressureStrategy(ImageAnalysis.STRATEGY_KEEP_ONLY_LATEST)
                .build()
            val reader = QrReader()
            frames.setAnalyzer(analysis) { image ->
                val text = image.use { reader.decode(it) }
                if (text != null && done.compareAndSet(false, true)) {
                    ContextCompat.getMainExecutor(context).execute { onResult(text) }
                }
            }
            runCatching {
                p.unbindAll()
                p.bindToLifecycle(owner, CameraSelector.DEFAULT_BACK_CAMERA, preview, frames)
            }.onFailure {
                // No back camera (a tablet, an emulator): the front one.
                runCatching { p.bindToLifecycle(owner, CameraSelector.DEFAULT_FRONT_CAMERA, preview, frames) }
            }
        }, ContextCompat.getMainExecutor(context))
        onDispose {
            provider?.unbindAll()
            analysis.shutdown()
        }
    }
    AndroidView({ view }, Modifier.fillMaxSize())
}

/** Finds a QR code in a camera frame's brightness (the Y plane), also when printed light on dark. */
private class QrReader {
    private val reader = MultiFormatReader().apply {
        setHints(mapOf(DecodeHintType.POSSIBLE_FORMATS to listOf(BarcodeFormat.QR_CODE), DecodeHintType.TRY_HARDER to true))
    }

    fun decode(image: ImageProxy): String? {
        val plane = image.planes.firstOrNull() ?: return null
        val buffer = plane.buffer.duplicate().apply { rewind() }
        val rowStride = plane.rowStride
        val width = image.width
        val height = image.height
        val data = ByteArray(width * height)
        // Rows may be padded: copy only the picture.
        for (y in 0 until height) {
            buffer.position(y * rowStride)
            buffer.get(data, y * width, minOf(width, buffer.remaining()))
        }
        val source = PlanarYUVLuminanceSource(data, width, height, 0, 0, width, height, false)
        for (s in listOf(source, source.invert())) {
            try {
                return reader.decodeWithState(BinaryBitmap(HybridBinarizer(s))).text
            } catch (_: NotFoundException) {
            } catch (_: Exception) {
            } finally {
                reader.reset()
            }
        }
        return null
    }
}
