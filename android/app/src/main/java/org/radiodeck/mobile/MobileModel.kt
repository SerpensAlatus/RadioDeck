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
    var peer by mutableStateOf<String?>(null)
        private set
    var feedback by mutableStateOf("")
        private set
    val terminal = mutableStateListOf<TerminalLine>()
    val drafts = mutableStateListOf<MailDraft>()
    private val transport = DemoTransport({ callsign })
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
        if (peer != null) { feedback = "Zuerst die Demo-Verbindung trennen."; return false }
        val call = normalizeCallsign(value)
        if (call == null) { feedback = "Ungültiges Rufzeichen/SSID."; return false }
        callsign = call
        preferences.edit().putString("callsign", call).apply()
        feedback = "Rufzeichen lokal gespeichert."
        return true
    }

    fun connect(value: String) {
        if (!transport.connect(value)) {
            feedback = "Ungültiges Zielrufzeichen."
            return
        }
        peer = transport.connectedPeer
        feedback = "Demo-Verbindung aktiv. Kein Funkbetrieb."
        terminal.clear()
    }

    fun disconnect() {
        transport.disconnect()
        peer = null
        feedback = "Demo-Verbindung getrennt."
    }

    fun send(value: String): Boolean {
        val lines = transport.send(value)
        if (lines.isEmpty()) return false
        terminal.addAll(lines)
        while (terminal.size > 200) terminal.removeAt(0)
        return true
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
