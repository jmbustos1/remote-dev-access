package dev.jmbustos.rda.app

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.Button
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp

/** Los equipos de la cuenta y la sesión en curso. */
@Composable
fun PcsScreen(modifier: Modifier = Modifier) {
    val st by ConnectController.state.collectAsState()
    val acct by AccountController.state.collectAsState()

    Column(
        modifier.verticalScroll(rememberScrollState()).padding(16.dp),
        verticalArrangement = Arrangement.spacedBy(12.dp),
    ) {
        Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
            StatusDot(st.signal == "connected")
            Text(signalText(st), modifier = Modifier.weight(1f),
                color = if (st.signal == "connected") Ns.Ok else MaterialTheme.colorScheme.onSurface)
            TextButton(shape = Sq, onClick = { ConnectController.refresh() }) { Text("Actualizar") }
        }
        acct.account?.let { Text("${it.device} · ${it.email}", color = Ns.Muted, style = MaterialTheme.typography.bodySmall) }

        if (st.phase != SessionPhase.None) {
            Panel {
                Text(st.pc, style = MaterialTheme.typography.titleLarge, fontFamily = FontFamily.Monospace)
                Text(
                    when (st.phase) {
                        SessionPhase.Connecting -> "Conectando…"
                        SessionPhase.Connected -> "✓ Conectado — ${st.rttMs} ms"
                        SessionPhase.Lost -> "✗ Conexión perdida, reintentando…"
                        SessionPhase.None -> ""
                    },
                    fontWeight = FontWeight.Bold,
                    color = if (st.phase == SessionPhase.Lost) MaterialTheme.colorScheme.error else Ns.Ok,
                )
                if (st.phase == SessionPhase.Connected || st.phase == SessionPhase.Lost) {
                    val term by TerminalController.state.collectAsState()
                    val live = term.pc == st.pc && (term.phase == TermPhase.Open || term.phase == TermPhase.Opening)
                    Button(shape = Sq, onClick = { TerminalController.show(st.pc) }, modifier = Modifier.fillMaxWidth()) {
                        Text(if (live) "Volver a la terminal" else "Abrir terminal")
                    }
                }
                OutlinedButton(shape = Sq, onClick = { ConnectController.disconnect() }) { Text("Desconectar") }
            }
        }

        st.error?.let { Text("Error: $it", color = MaterialTheme.colorScheme.error) }

        Kicker("Equipos")
        val pcs = st.devices.filter { it.kind == "pc" }
        if (pcs.isEmpty()) {
            Text(if (st.signal == "connected") "Todavía no hay computadores en tu cuenta. Agrégalos desde cada uno con la app de escritorio o `rda login`."
                else "Cargando tus equipos…", color = Ns.Muted)
        }
        pcs.forEach { d ->
            Panel {
                Row(verticalAlignment = Alignment.CenterVertically) {
                    Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(4.dp)) {
                        Text(d.name, style = MaterialTheme.typography.titleMedium, fontFamily = FontFamily.Monospace)
                        Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                            StatusDot(d.online)
                            Text(if (d.online) "en línea" else "desconectado", color = if (d.online) Ns.Ok else Ns.Muted)
                        }
                    }
                    Button(shape = Sq,
                        enabled = d.online && st.signal == "connected" && st.phase != SessionPhase.Connecting,
                        onClick = { ConnectController.connect(d.name) },
                    ) { Text(if (st.pc == d.name && st.phase != SessionPhase.None) "Reconectar" else "Conectar") }
                }
            }
        }
    }
}

private fun signalText(st: ConnectState) = when {
    st.signal == "connected" -> "Conectado ✓"
    st.signal == "connecting" -> "Conectando…"
    st.signal.startsWith("disconnected") -> "Sin conexión (${st.signal.removePrefix("disconnected: ")})"
    else -> st.signal
}
