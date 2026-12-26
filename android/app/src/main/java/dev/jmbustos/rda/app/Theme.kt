package dev.jmbustos.rda.app

import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Shapes
import androidx.compose.material3.darkColorScheme
import androidx.compose.runtime.Composable
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.unit.dp

/**
 * Colores de NetSpider, los mismos de la landing y del panel: negro de fondo, rojo
 * para la acción principal, blanco para el detalle y azul como secundario.
 */
object Ns {
    val Bg = Color(0xFF050506)
    val Bg2 = Color(0xFF0B0B0E)
    val Bg3 = Color(0xFF16161C)
    val Line = Color(0xFF2A2A31)
    val Text = Color(0xFFF5F5F7)
    val Muted = Color(0xFFA3A3AD)
    val Red = Color(0xFFE0202F)
    val RedHi = Color(0xFFFF4D5A)
    val Blue = Color(0xFF3F6FB4)
    val BlueHi = Color(0xFF6AA6E8)
    val Ok = Color(0xFF7EE0A2)
}

private val colors = darkColorScheme(
    primary = Ns.Red, onPrimary = Color.White,
    primaryContainer = Ns.Bg3, onPrimaryContainer = Ns.Text,
    secondary = Ns.BlueHi, onSecondary = Color.Black,
    secondaryContainer = Ns.Bg3, onSecondaryContainer = Ns.Text,
    tertiary = Ns.BlueHi,
    background = Ns.Bg, onBackground = Ns.Text,
    surface = Ns.Bg, onSurface = Ns.Text,
    surfaceVariant = Ns.Bg2, onSurfaceVariant = Ns.Muted,
    surfaceContainerLowest = Ns.Bg, surfaceContainerLow = Ns.Bg2, surfaceContainer = Ns.Bg2,
    surfaceContainerHigh = Ns.Bg3, surfaceContainerHighest = Ns.Bg3,
    outline = Ns.Line, outlineVariant = Ns.Line,
    error = Ns.RedHi, onError = Color.Black,
)

// Bauhaus: bloques rectos, sin esquinas redondeadas.
private val square = RoundedCornerShape(0.dp)

/** Forma de los botones: Material los hace cápsula por defecto y eso no sale del tema. */
val Sq = square
private val shapes = Shapes(extraSmall = square, small = square, medium = square, large = square, extraLarge = square)

@Composable
fun NetSpiderTheme(content: @Composable () -> Unit) {
    MaterialTheme(colorScheme = colors, shapes = shapes, content = content)
}
