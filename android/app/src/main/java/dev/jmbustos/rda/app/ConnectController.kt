package dev.jmbustos.rda.app

import android.content.Context
import dev.jmbustos.rda.mobile.Mobile
import dev.jmbustos.rda.mobile.PunchListener
import dev.jmbustos.rda.mobile.PunchSession
import dev.jmbustos.rda.mobile.SignalClient
import dev.jmbustos.rda.mobile.SignalListener
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.launch
import org.json.JSONArray

data class RemoteDevice(val name: String, val kind: String, val online: Boolean, val key: String = "")

enum class SessionPhase { None, Connecting, Connected, Lost }

data class ConnectState(
    val configured: Boolean = false,
    val signal: String = "sin configurar", // connecting | connected | disconnected: …
    val devices: List<RemoteDevice> = emptyList(),
    val pc: String = "",
    val phase: SessionPhase = SessionPhase.None,
    val peer: String = "",
    val rttMs: Long = 0,
    val error: String? = null,
)

/**
 * Señalización + sesión con un PC. Vive fuera de la UI (la sesión sobrevive al
 * cambiar de pestaña) y arranca/detiene el foreground service que mantiene la red
 * con la pantalla bloqueada.
 */
object ConnectController : SignalListener, PunchListener {
    private val scope = CoroutineScope(SupervisorJob() + Dispatchers.IO)
    private lateinit var appContext: Context
    private var client: SignalClient? = null
    private var session: PunchSession? = null

    // Cada intento de conexión lleva un número. Si al terminar ya no es el vigente (la
    // persona desconectó, eligió otro PC o salió de la cuenta), su resultado se descarta.
    private val attempt = java.util.concurrent.atomic.AtomicInteger()

    private val _state = MutableStateFlow(ConnectState())
    val state: StateFlow<ConnectState> = _state

    /** Conecta si este proceso todavía no lo hizo (ver MainActivity.onCreate). */
    fun ensureConfigured(context: Context) {
        if (client == null) configure(context)
    }

    /** (Re)conecta con la señalización como equipo de la cuenta de este teléfono. */
    fun configure(context: Context) {
        appContext = context.applicationContext
        client?.close()
        client = null
        val store = SettingsStore(appContext)
        val acct = store.loadAccount()
        val key = store.loadSshKey()
        if (acct == null || key == null) {
            _state.update { ConnectState() }
            return
        }
        _state.update { it.copy(configured = true, signal = "connecting", error = null, devices = emptyList()) }
        LogStore.app("INFO", "conectando a la señalización", "cuenta=${acct.email} nombre=${acct.device}")
        runCatching { Mobile.startSignalAccount(acct.signalingUrl, acct.account, acct.device, key, this) }
            .onSuccess { client = it }
            .onFailure { e -> _state.update { it.copy(signal = "disconnected: ${e.message}") } }
    }

    fun refresh() = client?.refreshDevices()

    /** Sesión vigente con el PC (la usa la terminal para abrir el canal QUIC). */
    fun session(): PunchSession? = session

    fun connect(pc: String) {
        val c = client ?: return
        if (_state.value.phase == SessionPhase.Connecting) return
        TerminalController.close() // la terminal vieja usaba la sesión anterior
        val old = session
        session = null
        _state.update { it.copy(pc = pc, phase = SessionPhase.Connecting, error = null, peer = "") }
        SessionService.start(appContext, pc) // red y CPU aseguradas desde el primer paquete
        val mine = attempt.incrementAndGet()
        scope.launch {
            // Cerrar la sesión anterior puede tardar varios segundos (espera al canal que se
            // esté abriendo): nunca en el hilo de la pantalla.
            runCatching { old?.close() }
            runCatching { c.connect(pc, this@ConnectController) }
                .onSuccess { s ->
                    if (attempt.get() != mine) { // cancelado mientras conectaba
                        runCatching { s.close() }
                        return@launch
                    }
                    session = s
                    LogStore.app("INFO", "sesión con $pc lista")
                }
                .onFailure { e ->
                    if (attempt.get() != mine) return@launch
                    LogStore.app("ERROR", "no se pudo conectar con $pc", "err=${e.message}")
                    _state.update { it.copy(phase = SessionPhase.None, error = e.message) }
                    SessionService.stop(appContext)
                }
        }
    }

    fun disconnect() {
        attempt.incrementAndGet() // un intento en curso queda sin efecto...
        runCatching { client?.cancel() } // ...y se detiene: si siguiera, cortaría la sesión siguiente
        TerminalController.close()
        val old = session
        session = null
        scope.launch { runCatching { old?.close() } } // puede tardar: fuera del hilo de la pantalla
        _state.update { it.copy(phase = SessionPhase.None, peer = "", rttMs = 0) }
        if (::appContext.isInitialized) SessionService.stop(appContext)
        LogStore.app("INFO", "sesión cerrada por el usuario")
    }

    // --- SignalListener (hilos de Go) ---

    override fun onSignalState(state: String) {
        _state.update { it.copy(signal = state) }
        if (state == "connected") refresh()
    }

    override fun onDevices(devicesJSON: String) {
        val arr = JSONArray(devicesJSON)
        val devs = (0 until arr.length()).map {
            val o = arr.getJSONObject(it)
            RemoteDevice(o.getString("name"), o.getString("kind"), o.getBoolean("online"), o.optString("key"))
        }
        _state.update { it.copy(devices = devs) }
    }

    // --- PunchListener (hilos de Go) ---

    override fun onPunchEvent(kind: String, addr: String, rttMs: Long, text: String) {
        if (_state.value.phase == SessionPhase.None) return // llegó tarde: ya se desconectó
        if (kind == "closed") {
            // La sesión se cerró sin que la app lo pidiera (p. ej. quitaron ese PC de la cuenta).
            LogStore.app("WARN", "sesión terminada", text)
            attempt.incrementAndGet()
            TerminalController.close()
            session = null
            _state.update { it.copy(phase = SessionPhase.None, peer = "", rttMs = 0, error = text) }
            SessionService.stop(appContext)
            return
        }
        _state.update {
            when (kind) {
                "connected" -> it.copy(phase = SessionPhase.Connected, peer = addr, rttMs = rttMs, error = null)
                "rtt" -> it.copy(rttMs = rttMs)
                "lost" -> it.copy(phase = SessionPhase.Lost)
                else -> it
            }
        }
        if (kind == "connected" || kind == "lost") SessionService.update(appContext, _state.value)
    }
}
