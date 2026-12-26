package dev.jmbustos.rda.app

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.rememberScrollState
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
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.unit.dp
import dev.jmbustos.rda.mobile.Mobile

/** Ajustes: la cuenta de este teléfono, los registros y, sin cuenta, el servidor. */
@Composable
fun SettingsScreen(store: SettingsStore, onLogs: () -> Unit, modifier: Modifier = Modifier) {
    val st by AccountController.state.collectAsState()
    var api by remember { mutableStateOf(store.apiBase()) }
    var confirm by remember { mutableStateOf(false) }

    Column(
        modifier.verticalScroll(rememberScrollState()).padding(16.dp),
        verticalArrangement = Arrangement.spacedBy(12.dp),
    ) {
        Kicker("Cuenta")
        val a = st.account
        if (a != null) {
            Text(a.email, style = MaterialTheme.typography.titleLarge)
            Text("Este teléfono: ${a.device}", fontFamily = FontFamily.Monospace)
            if (!confirm) {
                OutlinedButton(shape = Sq, onClick = { confirm = true }) { Text("Quitar este teléfono de la cuenta") }
            } else {
                Text("Dejará de ver tus equipos hasta que vuelvas a entrar.", color = Ns.Muted)
                Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    Button(shape = Sq, onClick = { AccountController.leave(); confirm = false }) { Text("Sí, quitarlo") }
                    OutlinedButton(shape = Sq, onClick = { confirm = false }) { Text("Cancelar") }
                }
            }
        } else {
            Text("Sin cuenta", style = MaterialTheme.typography.titleLarge)
            Text("Entra desde la pestaña Equipos.", color = Ns.Muted)
            OutlinedTextField(
                value = api, onValueChange = { api = it; store.saveApiBase(it) },
                label = { Text("Servidor de la cuenta") }, singleLine = true,
                supportingText = { Text("Cámbialo solo para probar contra otro servidor.") },
                trailingIcon = { if (api.isNotEmpty()) TextButton(shape = Sq, onClick = { api = ""; store.saveApiBase("") }) { Text("Borrar") } },
                keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Uri),
                modifier = Modifier.fillMaxWidth(),
            )
        }

        Kicker("Diagnóstico", Modifier.padding(top = 12.dp))
        Text("Si algo no conecta, los registros dicen en qué paso se quedó.", color = Ns.Muted)
        OutlinedButton(shape = Sq, onClick = onLogs) { Text("Ver registros") }
        Text("Versión ${BuildConfig.VERSION_NAME} · núcleo ${Mobile.version()}", color = Ns.Muted,
            style = MaterialTheme.typography.bodySmall, fontFamily = FontFamily.Monospace)
    }
}
