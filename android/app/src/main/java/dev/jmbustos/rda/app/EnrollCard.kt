package dev.jmbustos.rda.app

import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.material3.Button
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp

/** Etiqueta chica en mayúsculas, como en el panel. */
@Composable
fun Kicker(text: String, modifier: Modifier = Modifier) {
    Text(text.uppercase(), modifier, color = Ns.RedHi, fontFamily = FontFamily.Monospace,
        fontSize = 11.sp, letterSpacing = 2.sp, fontWeight = FontWeight.Bold)
}

/** Bloque con borde fino: el contenedor básico de la app. */
@Composable
fun Panel(modifier: Modifier = Modifier, content: @Composable () -> Unit) {
    Column(modifier.fillMaxWidth().border(1.dp, Ns.Line).background(Ns.Bg2).padding(16.dp),
        verticalArrangement = Arrangement.spacedBy(12.dp)) { content() }
}

/** Punto de estado: lleno = en línea, hueco = desconectado (no depende solo del color). */
@Composable
fun StatusDot(on: Boolean) {
    Box(Modifier.size(10.dp).then(
        if (on) Modifier.background(Ns.Ok, androidx.compose.foundation.shape.CircleShape)
        else Modifier.border(1.5.dp, Ns.Muted, androidx.compose.foundation.shape.CircleShape)))
}

/**
 * "Agrega este teléfono": nombre → código y espera → listo. La llave del teléfono se
 * crea aquí; no hay token ni contraseña que escribir en la app.
 */
@Composable
fun EnrollCard() {
    val st by AccountController.state.collectAsState()
    var name by rememberSaveable { mutableStateOf(AccountController.suggestedName()) }

    when (st.phase) {
        EnrollPhase.Pending -> Column(verticalArrangement = Arrangement.spacedBy(12.dp)) {
            Column(Modifier.fillMaxWidth().background(Ns.Blue).padding(20.dp), verticalArrangement = Arrangement.spacedBy(14.dp)) {
                Text("Revisa este código", color = androidx.compose.ui.graphics.Color.White,
                    style = MaterialTheme.typography.titleLarge, fontWeight = FontWeight.Bold)
                Text(st.code, Modifier.background(Ns.Bg).padding(horizontal = 18.dp, vertical = 12.dp),
                    fontFamily = FontFamily.Monospace, fontWeight = FontWeight.Bold, fontSize = 34.sp, letterSpacing = 3.sp)
                Text(
                    if (st.viaQr) "En el panel donde escaneaste el QR aparece este teléfono. Comprueba que muestre este mismo código y confírmalo ahí."
                    else "Se abrió la página de aprobación. Inicia sesión y comprueba que muestre este mismo código antes de aprobar.",
                    color = androidx.compose.ui.graphics.Color.White,
                )
            }
            Text("Esperando la aprobación…", color = Ns.Muted)
            OutlinedButton(shape = Sq, onClick = { AccountController.cancel() }) { Text("Cancelar") }
        }
        else -> Panel {
            Kicker("Cuenta")
            Text("Agrega este teléfono", style = MaterialTheme.typography.headlineSmall, fontWeight = FontWeight.Bold)
            Text("Verás tus equipos y podrás abrir una terminal en ellos. Se aprueba con tu cuenta; aquí no se escribe ninguna contraseña.",
                color = Ns.Muted)
            when (st.phase) {
                EnrollPhase.Denied -> Text("El pedido fue rechazado.", color = Ns.RedHi)
                EnrollPhase.Expired -> Text("El código venció sin que lo aprobaran. Inténtalo de nuevo.", color = Ns.RedHi)
                EnrollPhase.Error -> Text("No se pudo: ${st.error}", color = Ns.RedHi)
                else -> st.error?.let { Text(it, color = Ns.RedHi) }
            }
            OutlinedTextField(
                value = name, onValueChange = { name = it.lowercase().filter { c -> c.isLetterOrDigit() || c == '-' }.take(30) },
                label = { Text("Nombre de este teléfono") }, singleLine = true, modifier = Modifier.fillMaxWidth(),
                enabled = st.phase != EnrollPhase.Starting,
            )
            Button(shape = Sq, onClick = { AccountController.start(name) }, enabled = st.phase != EnrollPhase.Starting && name.isNotBlank(),
                modifier = Modifier.fillMaxWidth()) {
                Text(if (st.phase == EnrollPhase.Starting) "Pidiendo…" else "Agregar este teléfono")
            }
            Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                Box(Modifier.size(8.dp).background(Ns.BlueHi))
                Text("¿Estás frente al PC? En el panel, “Add device” → teléfono, y escanea el QR con la cámara.",
                    color = Ns.Muted, style = MaterialTheme.typography.bodySmall)
            }
        }
    }
}
