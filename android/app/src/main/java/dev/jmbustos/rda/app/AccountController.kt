package dev.jmbustos.rda.app

import android.app.Activity
import android.content.Context
import android.net.Uri
import android.os.Build
import com.google.mlkit.vision.barcode.common.Barcode
import com.google.mlkit.vision.codescanner.GmsBarcodeScannerOptions
import com.google.mlkit.vision.codescanner.GmsBarcodeScanning
import dev.jmbustos.rda.mobile.Mobile
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.delay
import kotlinx.coroutines.ensureActive
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.isActive
import kotlinx.coroutines.launch

enum class EnrollPhase { Idle, Working, Pending, Denied, Expired, Error }

data class AccountState(
    val account: AccountInfo? = null,
    val phase: EnrollPhase = EnrollPhase.Idle,
    val code: String = "", // con QR: el código que también muestra el panel
    val error: String? = null,
)

/**
 * La cuenta de este teléfono. Dos formas de entrar:
 *  - Iniciar sesión aquí con correo y contraseña.
 *  - Escanear el QR del panel (sin escribir nada); el dueño confirma en el panel.
 * En las dos, la llave del teléfono se crea aquí y no sale de él, y la contraseña no
 * se guarda: lo que queda es un certificado firmado por la cuenta.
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

    // La llave nace aquí y se guarda cifrada con el Keystore: no sale del teléfono.
    private fun publicKey(): String {
        val key = store.loadSshKey() ?: Mobile.generateSSHKey("netspider").privatePEM.also { store.saveSshKey(it) }
        return Mobile.publicKeyOf(key, "")
    }

    private fun enrolled(acct: AccountInfo) {
        store.saveAccount(acct)
        LogStore.app("INFO", "teléfono inscrito", "cuenta=${acct.email} nombre=${acct.device}")
        _state.update { AccountState(account = acct) }
        ConnectController.configure(appContext)
    }

    private fun busy(): Boolean = _state.value.phase == EnrollPhase.Working || _state.value.phase == EnrollPhase.Pending

    /** Entrar con correo y contraseña. */
    fun login(email: String, password: String, name: String) {
        if (_state.value.account != null || busy()) return
        val api = store.apiBase()
        _state.update { AccountState(phase = EnrollPhase.Working) }
        job = scope.launch {
            runCatching { Mobile.loginAndEnroll(api, email.trim(), password, name.ifBlank { suggestedName() }, publicKey()) }
                .onSuccess { r -> enrolled(AccountInfo(api, r.account, r.accountEmail, r.device, r.cert, r.ca, r.signalingURL)) }
                .onFailure { e ->
                    // Nunca loguear el correo ni la contraseña.
                    LogStore.app("WARN", "no se pudo iniciar sesión", "err=${e.message}")
                    _state.update { AccountState(phase = EnrollPhase.Error, error = e.message ?: e.toString()) }
                }
        }
    }

    /** Abre el escáner de QR (el de Google Play: la app no pide permiso de cámara). */
    fun scanQr(activity: Activity) {
        if (_state.value.account != null || busy()) return
        val options = GmsBarcodeScannerOptions.Builder().setBarcodeFormats(Barcode.FORMAT_QR_CODE).build()
        GmsBarcodeScanning.getClient(activity, options).startScan()
            .addOnSuccessListener { code -> fromLink(code.rawValue ?: "") }
            .addOnFailureListener { e ->
                LogStore.app("WARN", "el escáner de QR no está disponible", "err=${e.message}")
                _state.update {
                    it.copy(phase = EnrollPhase.Error,
                        error = "No se pudo abrir el escáner. Usa la cámara del teléfono: apunta al QR y abre el enlace.")
                }
            }
    }

    /**
     * Lo que trae el QR del panel (https://…/phone/?ticket=…) o el enlace de la app
     * (netspider://enroll?ticket=…). Solo se toma el ticket: el servidor es siempre el
     * de la app, un enlace no puede apuntarla a otro.
     */
    fun fromLink(link: String) {
        val ticket = runCatching { Uri.parse(link.trim()).getQueryParameter("ticket") }.getOrNull()
            ?.takeIf { it.matches(Regex("[0-9a-f]{16,64}")) }
        if (ticket == null) {
            _state.update { it.copy(phase = EnrollPhase.Error, error = "Ese código no es el del panel de NetSpider.") }
            return
        }
        if (_state.value.account != null) {
            _state.update { it.copy(error = "Este teléfono ya está en una cuenta. Quítalo en Ajustes para agregarlo a otra.") }
            return
        }
        enrollWithTicket(ticket)
    }

    private fun enrollWithTicket(ticket: String) {
        job?.cancel()
        val api = store.apiBase()
        _state.update { AccountState(phase = EnrollPhase.Working) }
        job = scope.launch {
            runCatching {
                val codes = Mobile.enrollStart(api, suggestedName(), publicKey(), ticket)
                LogStore.app("INFO", "inscripción pedida con el QR del panel", "codigo=${codes.userCode}")
                _state.update { it.copy(phase = EnrollPhase.Pending, code = codes.userCode) }
                var failures = 0
                while (isActive) {
                    delay(codes.interval * 1000L)
                    // Un corte de red no anula el pedido: se sigue preguntando.
                    val r = runCatching { Mobile.enrollPoll(api, codes.deviceCode) }.getOrElse { e ->
                        if (++failures > 20) throw e
                        null
                    } ?: continue
                    failures = 0
                    ensureActive() // "Cancelar" llegó mientras se preguntaba: no se inscribe
                    when (r.state) {
                        "approved" -> {
                            enrolled(AccountInfo(api, r.account, r.accountEmail, r.device, r.cert, r.ca, r.signalingURL))
                            return@launch
                        }
                        "denied" -> { _state.update { AccountState(phase = EnrollPhase.Denied) }; return@launch }
                        "expired" -> { _state.update { AccountState(phase = EnrollPhase.Expired) }; return@launch }
                    }
                }
            }.onFailure { e ->
                if (e is kotlinx.coroutines.CancellationException) throw e
                LogStore.app("ERROR", "no se pudo inscribir el teléfono", "err=${e.message}")
                _state.update { AccountState(phase = EnrollPhase.Error, error = e.message ?: e.toString()) }
            }
        }
    }

    /**
     * Guarda un certificado renovado, solo si este teléfono sigue en esa misma cuenta. Una
     * renovación que termina después de salir de la cuenta no la debe "revivir".
     */
    @Synchronized
    fun updateCert(accountId: String, cert: String) {
        val now = _state.value.account ?: return
        if (now.account != accountId || store.loadSshKey() == null) return
        val next = now.copy(cert = cert)
        store.saveAccount(next)
        _state.update { it.copy(account = next) }
    }

    fun cancel() {
        job?.cancel()
        _state.update { AccountState(account = it.account) }
    }

    /**
     * Quita este teléfono de la cuenta. Aquí siempre: se olvida la cuenta y se descarta la
     * llave (al volver a entrar se crea una nueva; la vieja queda revocada en la cuenta).
     * En el panel, si hay red: el aviso se firma con la llave antes de descartarla. Sin
     * red, el teléfono queda listado en el panel, pero sin su llave ya nadie puede usarlo.
     */
    fun leave() {
        val acct = _state.value.account ?: return
        val key = store.loadSshKey()
        ConnectController.disconnect()
        store.clearAccount()
        store.clearSshKey()
        _state.update { AccountState() }
        ConnectController.configure(appContext)
        if (key != null) scope.launch {
            runCatching { Mobile.leaveAccount(acct.api, acct.account, acct.device, key) }
                .onFailure {
                    LogStore.app("WARN", "no se pudo quitar del panel: quítalo ahí a mano", "err=${it.message}")
                    _state.update { s -> s.copy(error = "Este teléfono salió de la cuenta, pero no se pudo avisar al panel. Quítalo de la lista desde ahí.") }
                }
        }
    }
}
