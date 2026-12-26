package dev.jmbustos.rda.app

import android.content.Context
import android.security.keystore.KeyGenParameterSpec
import android.security.keystore.KeyProperties
import android.util.Base64
import java.security.KeyStore
import javax.crypto.Cipher
import javax.crypto.KeyGenerator
import javax.crypto.SecretKey
import javax.crypto.spec.GCMParameterSpec

/** Lo que guarda un teléfono inscrito en una cuenta. Nada de esto es secreto. */
data class AccountInfo(
    val api: String,
    val account: String,
    val email: String,
    val device: String,
    val cert: String,
    val ca: String,
    val signalingUrl: String,
)

/**
 * Lo que la app guarda. La llave del teléfono se cifra con AES-GCM usando una llave
 * que vive en el Android Keystore y nunca sale del hardware; lo demás no es secreto.
 */
class SettingsStore(context: Context) {
    private val prefs = context.getSharedPreferences("settings", Context.MODE_PRIVATE)

    /** Origen del panel y la API de cuentas (se cambia solo para probar contra otro servidor). */
    fun apiBase(): String = prefs.getString(KEY_API, null)?.takeIf { it.isNotBlank() } ?: DEFAULT_API

    fun saveApiBase(url: String) = prefs.edit().putString(KEY_API, url.trim().trimEnd('/')).apply()

    fun loadAccount(): AccountInfo? {
        val account = prefs.getString(ACCT + "account", null) ?: return null
        fun g(k: String) = prefs.getString(ACCT + k, "") ?: ""
        return AccountInfo(g("api"), account, g("email"), g("device"), g("cert"), g("ca"), g("signaling_url"))
    }

    fun saveAccount(a: AccountInfo) = prefs.edit()
        .putString(ACCT + "api", a.api).putString(ACCT + "account", a.account).putString(ACCT + "email", a.email)
        .putString(ACCT + "device", a.device).putString(ACCT + "cert", a.cert).putString(ACCT + "ca", a.ca)
        .putString(ACCT + "signaling_url", a.signalingUrl).apply()

    fun clearAccount() {
        val e = prefs.edit()
        prefs.all.keys.filter { it.startsWith(ACCT) }.forEach { e.remove(it) }
        e.apply()
    }

    /** Llave privada del teléfono (PEM), cifrada con el Keystore. */
    fun loadSshKey(): String? = prefs.getString(KEY_SSH, null)?.let(::decrypt)

    fun saveSshKey(pem: String) = prefs.edit().putString(KEY_SSH, encrypt(pem)).apply()

    fun clearSshKey() = prefs.edit().remove(KEY_SSH).apply()

    private fun key(): SecretKey {
        val ks = KeyStore.getInstance(ANDROID_KEYSTORE).apply { load(null) }
        (ks.getKey(KEY_ALIAS, null) as? SecretKey)?.let { return it }
        val gen = KeyGenerator.getInstance(KeyProperties.KEY_ALGORITHM_AES, ANDROID_KEYSTORE)
        gen.init(
            KeyGenParameterSpec.Builder(KEY_ALIAS, KeyProperties.PURPOSE_ENCRYPT or KeyProperties.PURPOSE_DECRYPT)
                .setBlockModes(KeyProperties.BLOCK_MODE_GCM)
                .setEncryptionPaddings(KeyProperties.ENCRYPTION_PADDING_NONE)
                .setKeySize(256)
                .build()
        )
        return gen.generateKey()
    }

    // Formato guardado: base64(iv):base64(texto cifrado + tag)
    private fun encrypt(plain: String): String {
        val cipher = Cipher.getInstance(TRANSFORMATION).apply { init(Cipher.ENCRYPT_MODE, key()) }
        val ct = cipher.doFinal(plain.toByteArray())
        return b64(cipher.iv) + ":" + b64(ct)
    }

    private fun decrypt(stored: String): String? = runCatching {
        val (iv, ct) = stored.split(":", limit = 2)
        val cipher = Cipher.getInstance(TRANSFORMATION)
        cipher.init(Cipher.DECRYPT_MODE, key(), GCMParameterSpec(128, unb64(iv)))
        String(cipher.doFinal(unb64(ct)))
    }.onFailure {
        LogStore.app("WARN", "no se pudo descifrar un secreto guardado", "err=${it.javaClass.simpleName}")
    }.getOrNull()

    private fun b64(b: ByteArray) = Base64.encodeToString(b, Base64.NO_WRAP)
    private fun unb64(s: String) = Base64.decode(s, Base64.NO_WRAP)

    private companion object {
        const val ANDROID_KEYSTORE = "AndroidKeyStore"
        const val KEY_ALIAS = "rda-settings"
        const val TRANSFORMATION = "AES/GCM/NoPadding"
        const val KEY_SSH = "ssh_private_key"
        const val KEY_API = "api_base"
        const val ACCT = "account_"
        const val DEFAULT_API = "https://app.netspider.aetern.dev"
    }
}
