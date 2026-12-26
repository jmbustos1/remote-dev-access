package dev.jmbustos.rda.app

import android.content.Context
import android.content.Intent
import android.net.Uri
import android.os.Build
import dev.jmbustos.rda.mobile.Mobile
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.isActive
import kotlinx.coroutines.launch

enum class EnrollPhase { Idle, Starting, Pending, Denied, Expired, Error }

data class AccountState(
    val account: AccountInfo? = null,
    val phase: EnrollPhase = EnrollPhase.Idle,
    val code: String = "",
    val viaQr: Boolean = false,
    val error: String? = null,
)

/**
 * La cuenta de este teléfono. Inscribirlo no pide token ni contraseña en la app: se
 * crea la llave aquí, se pide entrar y el dueño lo aprueba (en el navegador del
 * teléfono, o en el panel si se llegó escaneando su QR).
 */
object AccountController {
    private val scope = CoroutineScope(SupervisorJob() + Dispatchers.IO)
    private lateinit var appContext: Context
    private lateinit var store: SettingsStore
    private var job: Job? = null

    private val _state = MutableStateFlow(AccountState())
    val state: StateFlow<AccountState> = _state

    fun init(context: Context) {
        appContext = context.applicationContext
        store = SettingsStore(appContext)
        _state.update { it.copy(account = store.loadAccount()) }
    }

    /** Nombre sugerido para este teléfono ("Redmi Note 9" → "redmi-note-9"). */
    fun suggestedName(): String =
        Build.MODEL.lowercase().map { if (it.isLetterOrDigit()) it else '-' }.joinToString("")
            .replace(Regex("-+"), "-").trim('-').take(30).ifBlank { "telefono" }

    /**
     * Pide inscribir este teléfono. Con ticket (QR del panel) el dueño confirma en el
     * panel; sin ticket se abre la página de aprobación en el navegador.
     */
    fun start(name: String, ticket: String = "") {
        if (_state.value.account != null) {
            _state.update { it.copy(error = "Este teléfono ya está en una cuenta. Quítalo en Ajustes para agregarlo a otra.") }
            return
        }
        job?.cancel()
        val api = store.apiBase()
        _state.update { AccountState(phase = EnrollPhase.Starting, viaQr = ticket.isNotEmpty()) }
        job = scope.launch {
            runCatching {
                // La llave nace aquí y se guarda cifrada con el Keystore: no sale del teléfono.
                val key = store.loadSshKey() ?: Mobile.generateSSHKey("netspider").privatePEM.also { store.saveSshKey(it) }
                val codes = Mobile.enrollStart(api, name.ifBlank { suggestedName() }, Mobile.publicKeyOf(key, ""), ticket)
                LogStore.app("INFO", "inscripción pedida", "codigo=${codes.userCode} qr=${ticket.isNotEmpty()}")
                _state.update { it.copy(phase = EnrollPhase.Pending, code = codes.userCode) }
                if (ticket.isEmpty()) openBrowser(codes.verifyURL)
                while (isActive) {
                    delay(codes.interval * 1000L)
                    val r = Mobile.enrollPoll(api, codes.deviceCode)
                    when (r.state) {
                        "approved" -> {
                            val acct = AccountInfo(api, r.account, r.accountEmail, r.device, r.cert, r.ca, r.signalingURL)
                            store.saveAccount(acct)
                            LogStore.app("INFO", "teléfono inscrito", "cuenta=${r.accountEmail} nombre=${r.device}")
                            _state.update { AccountState(account = acct) }
                            ConnectController.configure(appContext, store.load())
                            return@launch
                        }
                        "denied" -> { _state.update { it.copy(phase = EnrollPhase.Denied) }; return@launch }
                        "expired" -> { _state.update { it.copy(phase = EnrollPhase.Expired) }; return@launch }
                    }
                }
            }.onFailure { e ->
                if (e is kotlinx.coroutines.CancellationException) throw e
                LogStore.app("ERROR", "no se pudo inscribir el teléfono", "err=${e.message}")
                _state.update { it.copy(phase = EnrollPhase.Error, error = e.message ?: e.toString()) }
            }
        }
    }

    fun cancel() {
        job?.cancel()
        _state.update { AccountState(account = it.account) }
    }

    /** Quita este teléfono de la cuenta (aquí siempre; en el panel, si hay red). */
    fun leave() {
        val acct = _state.value.account ?: return
        val key = store.loadSshKey()
        store.clearAccount()
        _state.update { AccountState() }
        ConnectController.disconnect()
        ConnectController.configure(appContext, store.load())
        if (key != null) scope.launch {
            runCatching { Mobile.leaveAccount(acct.api, acct.account, acct.device, key) }
                .onFailure { LogStore.app("WARN", "no se pudo quitar del panel: quítalo ahí a mano", "err=${it.message}") }
        }
    }

    private fun openBrowser(url: String) {
        runCatching {
            appContext.startActivity(Intent(Intent.ACTION_VIEW, Uri.parse(url)).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK))
        }.onFailure { LogStore.app("WARN", "no se pudo abrir el navegador", "url=$url") }
    }
}
