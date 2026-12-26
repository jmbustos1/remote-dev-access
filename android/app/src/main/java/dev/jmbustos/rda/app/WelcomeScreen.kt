package dev.jmbustos.rda.app

import android.app.Activity
import android.content.Intent
import android.net.Uri
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.Button
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.text.input.PasswordVisualTransformation
import androidx.compose.ui.text.input.VisualTransformation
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
        if (on) Modifier.background(Ns.Ok, CircleShape) else Modifier.border(1.5.dp, Ns.Muted, CircleShape)))
}

/**
 * Lo primero que se ve sin cuenta: entrar con correo y contraseña, o escanear el QR
 * del panel. Mientras se espera la confirmación de un QR, muestra el código.
 */
@Composable
fun WelcomeScreen(modifier: Modifier = Modifier) {
    val st by AccountController.state.collectAsState()
    val context = LocalContext.current
    val store = SettingsStore(context.applicationContext)
    var email by rememberSaveable { mutableStateOf("") }
    var password by rememberSaveable { mutableStateOf("") }
    var show by rememberSaveable { mutableStateOf(false) }
    val working = st.phase == EnrollPhase.Working
    fun open(path: String) = runCatching {
        context.startActivity(Intent(Intent.ACTION_VIEW, Uri.parse(store.apiBase() + path)))
    }

    Column(modifier.verticalScroll(rememberScrollState()).padding(16.dp), verticalArrangement = Arrangement.spacedBy(14.dp)) {
        if (st.phase == EnrollPhase.Pending) {
            Column(Modifier.fillMaxWidth().background(Ns.Blue).padding(20.dp), verticalArrangement = Arrangement.spacedBy(14.dp)) {
                Text("Revisa este código", color = Color.White, style = MaterialTheme.typography.titleLarge, fontWeight = FontWeight.Bold)
                Text(st.code, Modifier.background(Ns.Bg).padding(horizontal = 18.dp, vertical = 12.dp),
                    fontFamily = FontFamily.Monospace, fontWeight = FontWeight.Bold, fontSize = 34.sp, letterSpacing = 3.sp)
                Text("En el panel donde está el QR aparece este teléfono. Comprueba que muestre este mismo código y confírmalo ahí.",
                    color = Color.White)
            }
            Text("Esperando la confirmación…", color = Ns.Muted)
            OutlinedButton(shape = Sq, onClick = { AccountController.cancel() }) { Text("Cancelar") }
            return@Column
        }

        Kicker("NetSpider")
        Text("Entra a tu cuenta", style = MaterialTheme.typography.headlineMedium, fontWeight = FontWeight.Bold)
        Text("Verás tus equipos y podrás abrir una terminal en ellos.", color = Ns.Muted)

        when (st.phase) {
            EnrollPhase.Denied -> Text("El pedido fue rechazado en el panel.", color = Ns.RedHi)
            EnrollPhase.Expired -> Text("El código venció sin que lo confirmaran. Inténtalo de nuevo.", color = Ns.RedHi)
            else -> st.error?.let { Text(it, color = Ns.RedHi) }
        }

        OutlinedTextField(
            value = email, onValueChange = { email = it }, label = { Text("Correo") }, singleLine = true,
            keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Email), enabled = !working,
            modifier = Modifier.fillMaxWidth(),
        )
        OutlinedTextField(
            value = password, onValueChange = { password = it }, label = { Text("Contraseña") }, singleLine = true,
            visualTransformation = if (show) VisualTransformation.None else PasswordVisualTransformation(),
            trailingIcon = { TextButton(shape = Sq, onClick = { show = !show }) { Text(if (show) "Ocultar" else "Ver") } },
            keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Password), enabled = !working,
            modifier = Modifier.fillMaxWidth(),
        )
        Button(shape = Sq, onClick = { AccountController.login(email, password, AccountController.suggestedName()) },
            enabled = !working && email.isNotBlank() && password.isNotEmpty(), modifier = Modifier.fillMaxWidth()) {
            Text(if (working) "Entrando…" else "Iniciar sesión")
        }
        Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.SpaceBetween) {
            TextButton(shape = Sq, onClick = { open("/register/") }) { Text("Crear cuenta") }
            TextButton(shape = Sq, onClick = { open("/forgot/") }) { Text("Olvidé mi contraseña") }
        }

        Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(10.dp)) {
            Box(Modifier.weight(1f).background(Ns.Line).size(1.dp))
            Text("o", color = Ns.Muted)
            Box(Modifier.weight(1f).background(Ns.Line).size(1.dp))
        }
        OutlinedButton(shape = Sq, onClick = { (context as? Activity)?.let { AccountController.scanQr(it) } },
            enabled = !working, modifier = Modifier.fillMaxWidth()) { Text("Escanear el QR del panel") }
        Text("Si ya tienes la sesión abierta en un computador: en el panel, “Add device” → teléfono.",
            color = Ns.Muted, style = MaterialTheme.typography.bodySmall)
    }
}
