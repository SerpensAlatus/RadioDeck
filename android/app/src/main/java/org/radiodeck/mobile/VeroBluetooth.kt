package org.radiodeck.mobile

import android.annotation.SuppressLint
import android.bluetooth.*
import android.content.Context
import android.os.Handler
import android.os.Looper
import android.os.SystemClock
import androidx.compose.runtime.*
import java.util.UUID

/** Native Android GATT implementation. Hardware capability is established by GET_DEV_INFO,
 * not inferred from a device name or successful BLE connection. */
@SuppressLint("MissingPermission")
internal class VeroBluetooth(
    private val context: Context,
    private val ownCall: () -> String,
    private val onRx: (String, String) -> Unit,
    private val onAck: (String) -> Unit
) {
    companion object {
        private fun uuid(s: String) = UUID.fromString("0000$s-d102-11e1-9b23-00025b00a5a5")
        private val SERVICE = uuid("1100")
        private val WRITE = uuid("1101")
        private val NOTIFY = uuid("1102")
        private val CCCD = UUID.fromString("00002902-0000-1000-8000-00805f9b34fb")
    }
    var state by mutableStateOf("Kein Funkgerät verbunden")
        private set
    var radioName by mutableStateOf<String?>(null)
        private set
    var ready by mutableStateOf(false)
        private set
    var connecting by mutableStateOf(false)
        private set
    val diagnostics = mutableStateListOf<String>()
    private var selectedAddress: String? = null
    private var selectedClassic = true
    private var previouslyReady = false
    private var retryCount = 0
    private var readySince = 0L
    private var lastStatusPoll = 0L
    private val reconnectTask = Runnable {
        selectedAddress?.let { beginConnect(it, selectedClassic) }
    }
    var status by mutableStateOf<VeroProtocol.Status?>(null)
        private set
    var battery by mutableStateOf<Int?>(null)
        private set
    var rxHz by mutableStateOf<Long?>(null)
        private set
    var channelHz by mutableStateOf<Long?>(null)
        private set
    var sessionState by mutableStateOf("Kein AX.25-Link")
        private set
    var sessionPeer by mutableStateOf<String?>(null)
        private set
    var sessionConnected by mutableStateOf(false)
        private set
    var sessionBusy by mutableStateOf(false)
        private set
    private val handler = Handler(Looper.getMainLooper())
    private var gatt: BluetoothGatt? = null
    private var classic: ClassicVeroLink? = null
    private var writer: BluetoothGattCharacteristic? = null
    private var mtu = 23
    private var waiting: Request? = null
    private var writing = false
    private var deadline = 0L
    private var lastStatus = 0L
    private var lastBatteryPoll = 0L
    private var lastChannel = -1
    private var tuning: VeroProtocol.TuningSettings? = null
    private var channelTxDisabled: Boolean? = null
    var txHz by mutableStateOf<Long?>(null)
        private set
    private var frequencyModeActive by mutableStateOf(false)
    var frequencyBusy by mutableStateOf(false)
        private set
    var frequencyMessage by mutableStateOf("")
        private set
    private var tuneUnverified by mutableStateOf(false)
    private data class Tune(val hz: Long, val until: Long, var slot: Int = -1,
        var settings: ByteArray? = null)
    private var tune: Tune? = null
    private enum class TuneStep { SETTINGS, READ_SLOT, WRITE_SLOT, VERIFY_SLOT, SELECT, VERIFY_SELECTION, STATUS, FINAL_CHANNEL }
    private var nextTuneRead: Runnable? = null
    private var lastSendBlock = ""
    var regularChannelCount by mutableStateOf(0)
        private set
    var txProgress by mutableStateOf("")
        private set
    private var framePending = false
    private val queue = ArrayDeque<Request>()
    private val fragments = VeroProtocol.Fragments()
    private data class Request(val op: Int, val payload: ByteArray, val reply: Boolean = true, val tuneStep: TuneStep? = null)
    private val session = Ax25Session(ownCall, ::sendFrame, { sessionState = it },
        onRx, onAck)
    private val tick = object : Runnable {
        override fun run() {
            if (gatt == null && classic == null) return
            val now = SystemClock.elapsedRealtime()
            if (deadline != 0L && now >= deadline) {
                val request = waiting
                if (request?.tuneStep != null && !writing) {
                    waiting = null; deadline = 0
                    if (request.tuneStep == TuneStep.WRITE_SLOT) {
                        tune?.let { enqueueTune(VeroProtocol.CHANNEL, byteArrayOf(it.slot.toByte()), TuneStep.VERIFY_SLOT) }
                    } else finishTune(false, "Keine Antwort auf VFO-Kommando ${request.op}")
                } else if (!ready || writing || request?.op == VeroProtocol.SEND) {
                    fail("Bluetooth-Protokoll Timeout (Kommando ${request?.op ?: "Verbindungsaufbau"})"); return
                } else {
                    record("Keine Antwort auf Kommando ${request?.op ?: "?"}")
                    waiting = null; deadline = 0
                }
            }
            if (ready) {
                val nowTune = tune
                if (nowTune != null && now >= nowTune.until) finishTune(false, "VFO nicht vollständig bestätigt")
                val statusAge = now - maxOf(lastStatus, readySince)
                if (statusAge > 6000) status = null
                if (statusAge > 15000) { fail("Keine VERO-Statusantwort seit 15 s"); return }
                if (now - readySince > 20000 && statusAge < 6000) retryCount = 0
                if (ownCall() != "N0CALL") session.tick()
                syncSession()
                // Always poll even when notifications arrive; a keepalive is a read, not RF TX.
                if (now - lastStatusPoll > 1800 && waiting == null && !writing && queue.isEmpty()) {
                    lastStatusPoll = now
                    enqueue(VeroProtocol.STATUS)
                }
                if (now - lastBatteryPoll > 30000 && waiting == null && queue.isEmpty()) {
                    lastBatteryPoll = now; enqueue(VeroProtocol.BATTERY, byteArrayOf(0,4))
                }
            }
            pump()
            handler.postDelayed(this, 200)
        }
    }
    private fun syncSession() {
        sessionPeer = session.peer; sessionConnected = session.connected; sessionBusy = session.busy
    }
    val canEditCallsign: Boolean get() = session.peer == null && !session.hasTraffic && !framePending
    val canTuneFrequency: Boolean get() = ready && !frequencyBusy && sessionPeer == null &&
        !session.hasTraffic && !framePending && status?.tx == false && !frequencyModeActive
    val canStartPeer: Boolean get() = ready && !frequencyBusy && !tuneUnverified && !frequencyModeActive
    fun openPeer(target: String): Boolean {
        txProgress = ""; lastSendBlock = ""
        return (canStartPeer && !framePending && session.open(target)).also { syncSession() }
    }
    fun tuneFrequency(input: String): Boolean {
        val hz = VeroProtocol.parseSimplexMhz(input) ?: return false
        if (!canTuneFrequency) return false
        if (regularChannelCount !in 1..252) {
            frequencyMessage = "VFO-Speicherbereich des Geräts unbekannt"
            return false
        }
        tune = Tune(hz, SystemClock.elapsedRealtime() + 25000)
        frequencyBusy = true; tuneUnverified = true
        frequencyMessage = "Frequenz wird eingestellt …"
        enqueueTune(VeroProtocol.SETTINGS, byteArrayOf(), TuneStep.SETTINGS)
        pump()
        return true
    }
    private fun enqueueTune(op: Int, payload: ByteArray, step: TuneStep, reply: Boolean = true) {
        queue.add(Request(op, payload, reply, step))
    }
    private fun finishTune(ok: Boolean, reason: String) {
        nextTuneRead?.let { handler.removeCallbacks(it) }
        nextTuneRead = null
        queue.removeAll { it.tuneStep != null }
        tune = null; frequencyBusy = false; tuneUnverified = !ok
        frequencyMessage = reason
        record(reason)
        if (!ok) {
            enqueue(VeroProtocol.STATUS)
            if (lastChannel >= 0) enqueue(VeroProtocol.CHANNEL, byteArrayOf(lastChannel.toByte()))
            enqueue(VeroProtocol.SETTINGS)
        }
    }
    private fun retryTuneRead(op: Int, payload: ByteArray, step: TuneStep) {
        val transaction = tune ?: return
        val r = Runnable {
            nextTuneRead = null
            if (tune === transaction) { enqueueTune(op, payload, step); pump() }
        }
        nextTuneRead = r
        handler.postDelayed(r, 450)
    }
    private fun handleTuneReply(request: Request, payload: ByteArray) {
        val t = tune ?: return
        when (request.tuneStep) {
            TuneStep.SETTINGS -> {
                val decoded = VeroProtocol.tuningSettings(payload)
                val slot = decoded?.let { VeroProtocol.keypadSlot(it, regularChannelCount) }
                if (slot == null) { finishTune(false, "VFO-Slot nicht verfügbar"); return }
                t.slot = slot; t.settings = payload.copyOf()
                enqueueTune(VeroProtocol.CHANNEL, byteArrayOf(slot.toByte()), TuneStep.READ_SLOT)
            }
            TuneStep.READ_SLOT -> {
                val updated = VeroProtocol.simplexVfoRecord(payload, t.slot, regularChannelCount, t.hz)
                if (updated == null) { finishTune(false, "VFO-Slot nicht lesbar oder gesperrt"); return }
                enqueueTune(VeroProtocol.WRITE_CHANNEL, updated, TuneStep.WRITE_SLOT)
            }
            TuneStep.WRITE_SLOT -> retryTuneRead(VeroProtocol.CHANNEL, byteArrayOf(t.slot.toByte()), TuneStep.VERIFY_SLOT)
            TuneStep.VERIFY_SLOT -> {
                if (!VeroProtocol.readbackMatches(payload, t.slot, t.hz)) {
                    retryTuneRead(VeroProtocol.CHANNEL, byteArrayOf(t.slot.toByte()), TuneStep.VERIFY_SLOT)
                    return
                }
                val raw = t.settings ?: run { finishTune(false, "VFO-Einstellungen fehlen"); return }
                val selection = VeroProtocol.selectVfoA(raw, t.slot, regularChannelCount)
                    ?: run { finishTune(false, "VFO-Auswahl nicht möglich"); return }
                if (!raw.contentEquals(selection)) {
                    // This firmware can omit the settings-write ACK. Verify the subsequent read instead.
                    enqueueTune(VeroProtocol.WRITE_SETTINGS, selection, TuneStep.SELECT, false)
                }
                enqueueTune(VeroProtocol.SETTINGS, byteArrayOf(), TuneStep.VERIFY_SELECTION)
            }
            TuneStep.VERIFY_SELECTION -> {
                val decoded = VeroProtocol.tuningSettings(payload)
                val focus = payload.getOrNull(1)?.let { (VeroProtocol.u(it) shr 4) and 3 }
                if (decoded?.channelA != t.slot || (focus != 0 && focus != 1)) {
                    retryTuneRead(VeroProtocol.SETTINGS, byteArrayOf(), TuneStep.VERIFY_SELECTION)
                } else enqueueTune(VeroProtocol.STATUS, byteArrayOf(), TuneStep.STATUS)
            }
            TuneStep.STATUS -> {
                val actual = VeroProtocol.status(payload)
                if (actual == null || actual.channel != t.slot || actual.selectedVfo !in 0..1) {
                    retryTuneRead(VeroProtocol.STATUS, byteArrayOf(), TuneStep.STATUS)
                } else enqueueTune(VeroProtocol.CHANNEL, byteArrayOf(t.slot.toByte()), TuneStep.FINAL_CHANNEL)
            }
            TuneStep.FINAL_CHANNEL -> {
                if (!VeroProtocol.readbackMatches(payload, t.slot, t.hz) || status?.channel != t.slot) {
                    retryTuneRead(VeroProtocol.STATUS, byteArrayOf(), TuneStep.STATUS)
                } else {
                    finishTune(true, if (channelTxDisabled == true) "VFO bestätigt · Kanal TX-gesperrt"
                        else "VFO bestätigt · Simplex FM")
                }
            }
            TuneStep.SELECT, null -> Unit
        }
    }
    fun closePeer() = (ready && session.close()).also { syncSession() }
    fun cancelConnect(): Boolean {
        if (session.peer == null || session.connected) return false
        session.reset("Verbindungsversuch abgebrochen"); txProgress = ""
        queue.removeAll { it.op == VeroProtocol.SEND }
        if (waiting?.op != VeroProtocol.SEND) framePending = false
        syncSession()
        return true
    }
    fun sendText(text: String) = (ready && session.send(text)).also { syncSession() }
    private fun record(message: String) {
        val time = java.text.SimpleDateFormat("HH:mm:ss", java.util.Locale.getDefault()).format(java.util.Date())
        diagnostics.add(0, "$time  $message")
        while (diagnostics.size > 12) diagnostics.removeAt(diagnostics.lastIndex)
    }
    fun connect(address: String, useClassic: Boolean = true) {
        disconnect()
        selectedAddress = address
        selectedClassic = useClassic
        previouslyReady = false
        retryCount = 0
        beginConnect(address, useClassic)
    }
    private fun beginConnect(address: String, useClassic: Boolean) {
        record("Verbindungsaufbau: " + if (useClassic) "Classic SPP" else "BLE")
        val adapter = context.getSystemService(BluetoothManager::class.java)?.adapter
        if (adapter == null) { fail("Bluetooth fehlt", false); return }
        try {
            val device = adapter.getRemoteDevice(address)
            connecting = true
            if (useClassic) {
                if (device.bondState != BluetoothDevice.BOND_BONDED) {
                    fail("Für Classic zuerst das Funkgerät in Android koppeln", false); return
                }
                runCatching { adapter.cancelDiscovery() }
                state = "Classic SPP: Verbindung wird aufgebaut …"
                lateinit var link: ClassicVeroLink
                link = ClassicVeroLink(device,
                    { handler.post { if (classic === link) {
                        state = "Classic SPP: VERO-Protokoll wird geprüft …"
                        mtu = 247; deadline = 0; enqueue(VeroProtocol.INFO, byteArrayOf(3)); pump()
                    } } },
                    { frame -> handler.post { if (classic === link) handle(frame) } },
                    { error -> handler.post { if (classic === link) fail(error) } })
                classic = link
                deadline = SystemClock.elapsedRealtime() + 25000
                link.start()
                handler.post(tick)
                return
            }
            state = "BLE: Bluetooth-Verbindung wird aufgebaut …"
            gatt = device.connectGatt(context, false, callback, BluetoothDevice.TRANSPORT_LE)
            if (gatt == null) { fail("GATT nicht verfügbar"); return }
            deadline = SystemClock.elapsedRealtime() + 15000
            handler.post(tick)
        } catch (e: Exception) { fail("Bluetooth-Verbindung fehlgeschlagen: ${e.javaClass.simpleName}") }
    }
    fun disconnect(reason: String = "Kein Funkgerät verbunden") {
        if (ready || connecting) record(reason)
        handler.removeCallbacks(reconnectTask)
        selectedAddress = null
        previouslyReady = false
        retryCount = 0
        clearLink(reason)
    }
    private fun fail(reason: String, retry: Boolean = true) {
        record(reason)
        clearLink(reason)
        if (retry && previouslyReady && selectedAddress != null && retryCount < 5) {
            retryCount++
            val delay = (retryCount * 2L).coerceAtMost(10L)
            connecting = true
            state = "$reason · Neuverbindung $retryCount/5 in ${delay}s"
            handler.removeCallbacks(reconnectTask)
            handler.postDelayed(reconnectTask, delay * 1000)
        } else {
            selectedAddress = null
        }
    }
    private fun clearLink(reason: String) {
        handler.removeCallbacks(tick)
        val old = gatt; gatt = null
        val oldClassic = classic; classic = null; oldClassic?.close()
        runCatching { old?.disconnect(); old?.close() }
        writer = null; queue.clear(); waiting = null; writing = false; deadline = 0; mtu = 23
        framePending = false; fragments.clear(); ready = false; connecting = false
        radioName = null; status = null; battery = null; rxHz = null; channelHz = null; lastStatus = 0; lastStatusPoll = 0; readySince = 0; lastChannel = -1
        tuning = null; channelTxDisabled = null; txHz = null; regularChannelCount = 0
        frequencyModeActive = false
        nextTuneRead?.let { handler.removeCallbacks(it) }; nextTuneRead = null
        tune = null; frequencyBusy = false; tuneUnverified = false; frequencyMessage = ""
        txProgress = ""; lastSendBlock = ""
        session.reset("Kein AX.25-Link"); syncSession(); state = reason
    }
    private fun current(g: BluetoothGatt, block: () -> Unit) {
        handler.post { if (gatt === g) block() }
    }
    private val callback = object : BluetoothGattCallback() {
        override fun onConnectionStateChange(g: BluetoothGatt, result: Int, newState: Int) = current(g) {
            if (result != BluetoothGatt.GATT_SUCCESS || newState == BluetoothProfile.STATE_DISCONNECTED) {
                fail("Bluetooth getrennt (Status $result)")
            } else if (newState == BluetoothProfile.STATE_CONNECTED) {
                state = "Bluetooth verbunden, VERO-Dienst wird geprüft …"
                deadline = SystemClock.elapsedRealtime() + 10000
                if (!g.requestMtu(247)) if (!g.discoverServices()) fail("GATT-Dienstsuche fehlgeschlagen")
            }
        }
        override fun onMtuChanged(g: BluetoothGatt, value: Int, result: Int) = current(g) {
            if (result == BluetoothGatt.GATT_SUCCESS) mtu = value
            if (!g.discoverServices()) fail("GATT-Dienstsuche fehlgeschlagen")
        }
        override fun onServicesDiscovered(g: BluetoothGatt, result: Int) = current(g) {
            val service = g.getService(SERVICE)
            writer = service?.getCharacteristic(WRITE)
            val notify = service?.getCharacteristic(NOTIFY)
            val descriptor = notify?.getDescriptor(CCCD)
            if (result != BluetoothGatt.GATT_SUCCESS || writer == null || notify == null || descriptor == null) {
                fail("VERO-GATT-Dienst nicht gefunden")
            } else if (!g.setCharacteristicNotification(notify, true)) {
                fail("Benachrichtigungen nicht verfügbar")
            } else {
                @Suppress("DEPRECATION")
                descriptor.value = if (notify.properties and BluetoothGattCharacteristic.PROPERTY_NOTIFY != 0)
                    BluetoothGattDescriptor.ENABLE_NOTIFICATION_VALUE else BluetoothGattDescriptor.ENABLE_INDICATION_VALUE
                @Suppress("DEPRECATION")
                if (!g.writeDescriptor(descriptor)) fail("GATT-Abonnement fehlgeschlagen")
            }
        }
        override fun onDescriptorWrite(g: BluetoothGatt, descriptor: BluetoothGattDescriptor, result: Int) = current(g) {
            if (result != BluetoothGatt.GATT_SUCCESS) fail("GATT-Abonnement abgelehnt")
            else { deadline = 0; enqueue(VeroProtocol.INFO, byteArrayOf(3)); pump() }
        }
        override fun onCharacteristicWrite(g: BluetoothGatt, characteristic: BluetoothGattCharacteristic, result: Int) = current(g) {
            writing = false
            if (result != BluetoothGatt.GATT_SUCCESS) fail("Bluetooth-Schreibfehler $result")
            else {
                if (waiting?.reply == false) { waiting = null; deadline = 0 }
                else if (waiting == null) deadline = 0
                pump()
            }
        }
        @Deprecated("compatibility callback")
        override fun onCharacteristicChanged(g: BluetoothGatt, characteristic: BluetoothGattCharacteristic) {
            @Suppress("DEPRECATION") val bytes = characteristic.value?.copyOf() ?: return
            current(g) { if (characteristic.uuid == NOTIFY) handle(bytes) }
        }
        override fun onCharacteristicChanged(g: BluetoothGatt, characteristic: BluetoothGattCharacteristic, value: ByteArray) {
            val bytes = value.copyOf()
            current(g) { if (characteristic.uuid == NOTIFY) handle(bytes) }
        }
    }
    private fun enqueue(op: Int, payload: ByteArray = byteArrayOf(), reply: Boolean = true) {
        if (op in listOf(VeroProtocol.STATUS, VeroProtocol.CHANNEL, VeroProtocol.SETTINGS) &&
            queue.any { it.op == op && it.tuneStep == null && it.payload.contentEquals(payload) }) return
        queue.add(Request(op, payload, reply))
    }
    private fun pump() {
        val link = classic
        val g = gatt
        val ch = writer
        if (link == null && (g == null || ch == null)) return
        if (waiting != null || writing || queue.isEmpty()) return
        val request = queue.removeFirst()
        if (request.tuneStep != null && tune == null) { pump(); return }
        // Never start a tuning write while the radio is currently transmitting.
        if (request.tuneStep != null && request.op in listOf(VeroProtocol.WRITE_CHANNEL, VeroProtocol.WRITE_SETTINGS)
            && status?.tx != false) {
            finishTune(false, "Funkgerät gerade nicht abstimmbereit"); return
        }
        waiting = request; writing = true; deadline = SystemClock.elapsedRealtime() + 5000
        if (link != null) {
            val accepted = link.write(VeroProtocol.command(request.op, request.payload)) { ok ->
                handler.post {
                    if (classic === link) {
                        writing = false
                        if (!ok) fail("RFCOMM Schreibfehler")
                        else {
                            if (waiting?.reply == false) { waiting = null; deadline = 0 }
                            else if (waiting == null) deadline = 0
                            pump()
                        }
                    }
                }
            }
            if (!accepted) fail("RFCOMM Schreibvorgang konnte nicht gestartet werden")
            return
        }
        if (g == null || ch == null) return
        @Suppress("DEPRECATION")
        ch.value = VeroProtocol.command(request.op, request.payload)
        ch.writeType = if (ch.properties and BluetoothGattCharacteristic.PROPERTY_WRITE != 0)
            BluetoothGattCharacteristic.WRITE_TYPE_DEFAULT else BluetoothGattCharacteristic.WRITE_TYPE_NO_RESPONSE
        @Suppress("DEPRECATION")
        if (!g.writeCharacteristic(ch)) fail("GATT Schreibvorgang konnte nicht gestartet werden")
    }
    private fun blocked(reason: String): Boolean {
        txProgress = reason
        if (reason != lastSendBlock) { record(reason); lastSendBlock = reason }
        return false
    }
    private fun sendFrame(frame: ByteArray): Boolean {
        val s = status ?: return blocked("Warte auf Funkgerätestatus")
        if (!canStartPeer || ownCall() == "N0CALL") return false
        if (framePending || waiting != null || writing || queue.isNotEmpty()) return false
        if (s.tx || s.rx || s.rssi != 0 || SystemClock.elapsedRealtime() - lastStatus > 6000)
            return blocked("Warte auf freien Funkkanal")
        val channel = VeroProtocol.transmitChannel(s, tuning)
            ?: return blocked("Aktiver VFO nicht eindeutig · RX-Kanal ${s.channel}")
        if (channelTxDisabled == true) return blocked("Funkgerät meldet TX-Sperre auf CH $channel")
        if (channelTxDisabled == null || txHz == null) return blocked("Warte auf Kanalparameter")
        val limit = (mtu - 3 - 4 - 2).coerceIn(1, 200)
        VeroProtocol.fragments(frame, limit, channel).forEach { enqueue(VeroProtocol.SEND, it) }
        framePending = true
        lastSendBlock = ""
        txProgress = "TNC-Befehl · CH $channel"
        record("TNC → CH $channel · ${frame.size} Bytes")
        pump(); return true
    }
    private fun handle(bytes: ByteArray) {
        val m = VeroProtocol.parse(bytes) ?: return
        val data = m.data
        if (data.isEmpty()) return
        if (m.op == VeroProtocol.EVENT) {
            val payload = data.copyOfRange(1, data.size)
            when (VeroProtocol.u(data[0])) {
                1 -> updateStatus(payload)
                2 -> incoming(payload)
                5 -> { tuning = null; channelTxDisabled = null; txHz = null
                    enqueue(VeroProtocol.SETTINGS)
                    if (lastChannel >= 0) enqueue(VeroProtocol.CHANNEL, byteArrayOf(lastChannel.toByte()))
                }
                6 -> { tuning = VeroProtocol.tuningSettings(payload) }
                12 -> { txProgress = "TNC meldet Daten-TX"; record("TNC-Daten-TX gemeldet") }
                14 -> { if (payload.size >= 14) {
                    val wasActive = frequencyModeActive
                    frequencyModeActive = VeroProtocol.u(payload[13]) != 0
                    rxHz = if (frequencyModeActive)
                        VeroProtocol.number(payload,0,4)?.and(0x3fffffffL) else channelHz
                    if (frequencyModeActive) {
                        txHz = VeroProtocol.number(payload,4,4)?.and(0x3fffffffL)?.takeIf { it > 0 }
                    } else if (wasActive) {
                        txHz = null; channelTxDisabled = null
                        if (lastChannel >= 0) enqueue(VeroProtocol.CHANNEL, byteArrayOf(lastChannel.toByte()))
                    }
                } }
            }
            return
        }
        if (m.op == VeroProtocol.RX) {
            incoming(data.copyOfRange(1,data.size)); return
        }
        if (!m.reply) return
        val request = waiting
        if (request?.op != m.op) return
        waiting = null; deadline = if (writing) SystemClock.elapsedRealtime() + 5000 else 0
        if (VeroProtocol.u(data[0]) != 0) {
            if (request.tuneStep != null) {
                finishTune(false, "VFO-Kommando ${m.op} abgelehnt (${VeroProtocol.u(data[0])})")
                pump(); return
            }
            if (m.op == VeroProtocol.INFO || m.op == VeroProtocol.SEND) {
                fail("VERO-Kommando ${m.op} abgelehnt (${VeroProtocol.u(data[0])})"); return
            }
            pump(); return
        }
        val payload = data.copyOfRange(1,data.size)
        when (m.op) {
            VeroProtocol.INFO -> {
                val id = VeroProtocol.number(payload,1,2)?.toInt()
                val model = VeroProtocol.radioModel(id)
                if (model == null) { fail("Unbekannte VERO-Hardware: $id", false); return }
                radioName = model
                regularChannelCount = payload.getOrNull(8)?.let { VeroProtocol.u(it) } ?: 0
                ready = true; connecting = false; previouslyReady = true
                readySince = SystemClock.elapsedRealtime(); lastStatusPoll = readySince
                state = "$radioName · " + (if (classic != null) "Classic SPP" else "BLE") + " · Protokoll bestätigt"
                record("VERO bestätigt: $model (ID $id)")
                enqueue(VeroProtocol.SUBSCRIBE, byteArrayOf(1,2,5,6,12,14), false)
                enqueue(VeroProtocol.SETTINGS)
                enqueue(VeroProtocol.STATUS)
                enqueue(VeroProtocol.BATTERY,byteArrayOf(0,4)); lastBatteryPoll = SystemClock.elapsedRealtime()
            }
            VeroProtocol.STATUS -> updateStatus(payload)
            VeroProtocol.SETTINGS -> tuning = VeroProtocol.tuningSettings(payload)
            VeroProtocol.BATTERY -> if (payload.size >= 3 && VeroProtocol.u(payload[1]) == 4)
                battery = VeroProtocol.u(payload[2]).takeIf { it <= 100 }
            VeroProtocol.CHANNEL -> if (payload.size >= 14 && VeroProtocol.u(payload[0]) == lastChannel) {
                channelHz = VeroProtocol.number(payload,5,4)?.and(0x3fffffffL)?.takeIf { it > 0 }
                channelTxDisabled = VeroProtocol.u(payload[13]) and 1 != 0
                if (!frequencyModeActive) {
                    txHz = VeroProtocol.number(payload,1,4)?.and(0x3fffffffL)?.takeIf { it > 0 }
                    rxHz = channelHz
                }
            }
            VeroProtocol.SEND -> if (queue.none { it.op == VeroProtocol.SEND }) {
                framePending = false
                txProgress = "TNC-ACK · HF noch nicht bestätigt"
                record("TNC-ACK empfangen")
            }
        }
        if (request.tuneStep != null) handleTuneReply(request, payload)
        pump()
    }
    private fun updateStatus(payload: ByteArray) {
        val next = VeroProtocol.status(payload) ?: return
        val previous = status
        status = next; lastStatus = SystemClock.elapsedRealtime()
        if (next.tx && previous?.tx != true) {
            txProgress = "Funkgerät meldet TX"; record("HF-TX-Status aktiv")
        }
        if (lastChannel != next.channel) {
            lastChannel = next.channel; channelHz = null; rxHz = null
            channelTxDisabled = null; txHz = null
            enqueue(VeroProtocol.CHANNEL, byteArrayOf(next.channel.toByte()))
            enqueue(VeroProtocol.SETTINGS)
        }
        if (previous != null && previous.selectedVfo != next.selectedVfo) enqueue(VeroProtocol.SETTINGS)
    }
    private fun incoming(payload: ByteArray) {
        val bytes = fragments.accept(payload) ?: return
        val frame = Ax25.decode(bytes) ?: return
        if (ownCall() != "N0CALL") session.receive(frame)
        // Independently show monitored UI frames without pretending a session exists.
        if (frame.control and 0xef == 3 && frame.info.isNotEmpty())
            onRx(frame.from, "[UI an ${frame.to}] " + frame.info.toString(Charsets.UTF_8))
        syncSession()
    }
}
