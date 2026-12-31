package org.radiodeck.mobile

import android.app.Application
import android.os.BatteryManager
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateListOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.lifecycle.AndroidViewModel
import org.json.JSONArray
import org.json.JSONObject
import java.util.UUID

data class MailDraft(val id: String, val to: String, val subject: String, val body: String)

class MobileModel(app: Application) : AndroidViewModel(app) {
    private val preferences = app.getSharedPreferences("radiodeck", 0)
    var callsign by mutableStateOf(preferences.getString("callsign", "N0CALL") ?: "N0CALL")
        private set
    val peer: String? get() = radio.sessionPeer
    var feedback by mutableStateOf("")
        private set
    val terminal = mutableStateListOf<TerminalLine>()
    val drafts = mutableStateListOf<MailDraft>()
    internal val radio = VeroBluetooth(app, { callsign },
        { from, text -> append(from, text) },
        { text -> append(callsign, text) })
    private fun append(from: String, text: String) {
        terminal.add(TerminalLine(from, text, System.currentTimeMillis()))
        while (terminal.size > 200) terminal.removeAt(0)
    }
    override fun onCleared() {
        radio.disconnect()
        super.onCleared()
    }
    val phoneBattery: Int?
        get() = appBattery()

    private fun appBattery(): Int? =
        getApplication<Application>().getSystemService(BatteryManager::class.java)
            ?.getIntProperty(BatteryManager.BATTERY_PROPERTY_CAPACITY)?.takeIf { it in 0..100 }

    init {
        runCatching {
            val data = JSONArray(preferences.getString("drafts", "[]"))
            for (i in 0 until data.length()) {
                val entry = data.getJSONObject(i)
                drafts.add(MailDraft(entry.getString("id"), entry.getString("to"),
                    entry.getString("subject"), entry.getString("body")))
            }
        }.onFailure { feedback = "Lokale Entwürfe konnten nicht vollständig gelesen werden." }
    }

    fun saveCallsign(value: String): Boolean {
        if (peer != null || radio.txEnabled) { feedback = "Zuerst die AX.25-Verbindung trennen."; return false }
        val call = normalizeCallsign(value)
        if (call == null) { feedback = "Ungültiges Rufzeichen/SSID."; return false }
        callsign = call
        preferences.edit().putString("callsign", call).apply()
        feedback = "Rufzeichen lokal gespeichert."
        return true
    }

    fun connect(value: String) {
        feedback = if (radio.openPeer(value)) "" else "Funkgerät, TX-Freigabe und gültige Rufzeichen prüfen."
    }
    fun disconnect() {
        if (!radio.closePeer()) feedback = "Verbindung ist noch nicht trennbereit. TX-Freigabe ausschalten zum Abbrechen."
    }
    fun send(value: String): Boolean {
        val ok = radio.sendText(value)
        feedback = if (ok) "" else "Nicht sendebereit oder mehr als 127 UTF-8-Bytes."
        return ok
    }

    fun saveDraft(to: String, subject: String, body: String): Boolean {
        val address = normalizeCallsign(to) ?: return false
        if (subject.isBlank() || body.isBlank() || drafts.size >= 100) return false
        drafts.add(0, MailDraft(UUID.randomUUID().toString(), address, subject.trim(), body.trim()))
        persistDrafts()
        return true
    }

    fun deleteDraft(id: String) {
        drafts.removeAll { it.id == id }
        persistDrafts()
    }

    private fun persistDrafts() {
        val data = JSONArray()
        drafts.forEach { draft ->
            data.put(JSONObject().put("id", draft.id).put("to", draft.to)
                .put("subject", draft.subject).put("body", draft.body))
        }
        preferences.edit().putString("drafts", data.toString()).apply()
    }
}
