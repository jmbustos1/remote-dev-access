package dev.jmbustos.rda.app

import android.Manifest
import android.content.Intent
import android.content.pm.PackageManager
import android.os.Build
import android.os.Bundle
import androidx.activity.ComponentActivity
import androidx.activity.compose.setContent
import androidx.activity.enableEdgeToEdge
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.padding
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.PlayArrow
import androidx.compose.material.icons.filled.Settings
import androidx.compose.material3.Icon
import androidx.compose.material3.NavigationBar
import androidx.compose.material3.NavigationBarItem
import androidx.compose.material3.Scaffold
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.activity.compose.BackHandler
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.vector.ImageVector
import dev.jmbustos.rda.mobile.Mobile

private enum class Tab(val label: String, val icon: ImageVector) {
    Pcs("Equipos", Icons.Filled.PlayArrow),
    Settings("Ajustes", Icons.Filled.Settings),
}

class MainActivity : ComponentActivity() {
    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        enableEdgeToEdge()

        // Una vez por proceso (no "si es la primera vez que se crea la pantalla"): si Android
        // cerró la app en segundo plano, el proceso es nuevo aunque la pantalla se restaure.
        if (!LogStore.attached) {
            LogStore.attached = true
            // verbose=true: el core manda también DEBUG; la pestaña Logs decide qué mostrar.
            Mobile.setLogListener(LogStore, true)
            LogStore.app("INFO", "app iniciada", "app=${BuildConfig.VERSION_NAME} core=${Mobile.version()}")
        }
        val settings = SettingsStore(applicationContext)
        TerminalController.init(this)
        AccountController.init(this)
        // También al volver tras haber sido cerrada en segundo plano por Android: el
        // proceso es nuevo (la conexión se perdió) aunque la pantalla se restaure.
        ConnectController.ensureConfigured(this)
        if (savedInstanceState == null) handleLink(intent)
        // Android 13+: sin este permiso la notificación de sesión activa no se ve.
        if (Build.VERSION.SDK_INT >= 33 &&
            checkSelfPermission(Manifest.permission.POST_NOTIFICATIONS) != PackageManager.PERMISSION_GRANTED
        ) {
            requestPermissions(arrayOf(Manifest.permission.POST_NOTIFICATIONS), 1)
        }
        lifecycle.addObserver(object : androidx.lifecycle.DefaultLifecycleObserver {
            // Android puede cortar la red de la app en segundo plano: dejarlo en los
            // logs permite correlacionar errores como "sendto: operation not permitted".
            override fun onStart(owner: androidx.lifecycle.LifecycleOwner) =
                LogStore.app("INFO", "app en primer plano")
            override fun onStop(owner: androidx.lifecycle.LifecycleOwner) =
                LogStore.app("INFO", "app en segundo plano")
        })

        setContent {
            NetSpiderTheme { App(settings) }
        }
    }

    override fun onNewIntent(intent: Intent) {
        super.onNewIntent(intent)
        handleLink(intent)
    }

    /**
     * netspider://enroll?ticket=… : se llegó escaneando el QR del panel. El teléfono
     * pide entrar con ese ticket y el dueño confirma en el panel. El servidor es
     * siempre el configurado en la app: el enlace no puede apuntarla a otro.
     */
    private fun handleLink(intent: Intent?) {
        val uri = intent?.data ?: return
        if (uri.scheme != "netspider" || uri.host != "enroll") return
        intent.data = null // que una rotación de pantalla no lo repita
        LogStore.app("INFO", "enlace de inscripción recibido (QR del panel)")
        AccountController.fromLink(uri.toString())
    }
}

@Composable
private fun App(settings: SettingsStore) {
    var tab by rememberSaveable { mutableIntStateOf(Tab.Pcs.ordinal) }
    var logs by rememberSaveable { mutableStateOf(false) }
    val term by TerminalController.state.collectAsState()
    val acct by AccountController.state.collectAsState()
    // Al entrar por un enlace o un QR, lo que hay que ver (el código, los equipos)
    // está en la primera pestaña: ir ahí esté donde esté la app.
    LaunchedEffect(acct.phase) {
        if (acct.phase == EnrollPhase.Working || acct.phase == EnrollPhase.Pending) { tab = Tab.Pcs.ordinal; logs = false }
    }
    if (term.visible) {
        TerminalScreen() // pantalla completa; "‹ PCs" o atrás vuelve a las pestañas
        return
    }
    BackHandler(enabled = logs) { logs = false }
    Scaffold(
        bottomBar = {
            NavigationBar {
                Tab.entries.forEach { t ->
                    NavigationBarItem(
                        selected = tab == t.ordinal && !logs,
                        onClick = { tab = t.ordinal; logs = false },
                        icon = { Icon(t.icon, contentDescription = t.label) },
                        label = { Text(t.label) },
                    )
                }
            }
        },
    ) { padding ->
        val mod = Modifier.padding(padding).fillMaxSize()
        when {
            logs -> LogsScreen(mod)
            Tab.entries[tab] == Tab.Pcs -> if (acct.account == null) WelcomeScreen(mod) else PcsScreen(mod)
            else -> SettingsScreen(settings, onLogs = { logs = true }, modifier = mod)
        }
    }
}
