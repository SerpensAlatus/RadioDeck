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
    var txEnabled by mutableStateOf(false)
        private set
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
    private var framePending = false
    private val queue = ArrayDeque<Request>()
    private val fragments = VeroProtocol.Fragments()
    private data class Request(val op: Int, val payload: ByteArray, val reply: Boolean = true)
    private val session = Ax25Session(ownCall, ::sendFrame, { sessionState = it },
        onRx, onAck)
    private val tick = object : Runnable {
        override fun run() {
            if (gatt == null && classic == null) return
            val now = SystemClock.elapsedRealtime()
            if (deadline != 0L && now >= deadline) {
                val request = waiting
                if (!ready || writing || request?.op == VeroProtocol.SEND) {
                    disconnect("Bluetooth-Protokoll Timeout"); return
                }
                waiting = null; deadline = 0
            }
            if (ready) {
                if (now - lastStatus > 6000) status = null
                if (now - lastStatus > 2000 && waiting == null && queue.isEmpty()) enqueue(VeroProtocol.STATUS)
                if (now - lastBatteryPoll > 30000 && waiting == null && queue.isEmpty()) {
                    lastBatteryPoll = now; enqueue(VeroProtocol.BATTERY, byteArrayOf(0,4))
                }
                if (txEnabled) session.tick()
                syncSession()
            }
            pump()
            handler.postDelayed(this, 200)
        }
    }
    private fun syncSession() {
        sessionPeer = session.peer; sessionConnected = session.connected; sessionBusy = session.busy
    }
    fun enableTx(enabled: Boolean) {
        if (!enabled) {
            txEnabled = false
            // Abort the link rather than completing a queued transmission after TX is disabled.
            if (framePending || waiting?.op == VeroProtocol.SEND) {
                disconnect("TX gesperrt – Funkverbindung zur Sicherheit getrennt"); return
            }
            queue.removeAll { it.op == VeroProtocol.SEND }
            session.reset("TX gesperrt"); syncSession()
        } else if (ready && ownCall() != "N0CALL") txEnabled = true
    }
    fun openPeer(target: String) = (ready && txEnabled && session.open(target)).also { syncSession() }
    fun closePeer() = (ready && txEnabled && session.close()).also { syncSession() }
    fun sendText(text: String) = (ready && txEnabled && session.send(text)).also { syncSession() }
    fun connect(address: String, useClassic: Boolean = true) {
        disconnect()
        val adapter = context.getSystemService(BluetoothManager::class.java)?.adapter
        if (adapter == null) { state = "Bluetooth fehlt"; return }
        try {
            val device = adapter.getRemoteDevice(address)
            connecting = true
            if (useClassic) {
                if (device.bondState != BluetoothDevice.BOND_BONDED) {
                    disconnect("Für Classic zuerst das Funkgerät in Android koppeln"); return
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
                    { error -> handler.post { if (classic === link) disconnect(error) } })
                classic = link
                deadline = SystemClock.elapsedRealtime() + 25000
                link.start()
                handler.post(tick)
                return
            }
            state = "BLE: Bluetooth-Verbindung wird aufgebaut …"
            gatt = device.connectGatt(context, false, callback, BluetoothDevice.TRANSPORT_LE)
            if (gatt == null) { disconnect("GATT nicht verfügbar"); return }
            deadline = SystemClock.elapsedRealtime() + 15000
            handler.post(tick)
        } catch (_: Exception) { disconnect("Bluetooth-Verbindung fehlgeschlagen") }
    }
    fun disconnect(reason: String = "Kein Funkgerät verbunden") {
        handler.removeCallbacks(tick)
        val old = gatt; gatt = null
        val oldClassic = classic; classic = null; oldClassic?.close()
        runCatching { old?.disconnect(); old?.close() }
        writer = null; queue.clear(); waiting = null; writing = false; deadline = 0; mtu = 23
        framePending = false; fragments.clear(); ready = false; connecting = false; txEnabled = false
        radioName = null; status = null; battery = null; rxHz = null; channelHz = null; lastStatus = 0; lastChannel = -1
        session.reset("Kein AX.25-Link"); syncSession(); state = reason
    }
    private fun current(g: BluetoothGatt, block: () -> Unit) {
        handler.post { if (gatt === g) block() }
    }
    private val callback = object : BluetoothGattCallback() {
        override fun onConnectionStateChange(g: BluetoothGatt, result: Int, newState: Int) = current(g) {
            if (result != BluetoothGatt.GATT_SUCCESS || newState == BluetoothProfile.STATE_DISCONNECTED) {
                disconnect("Bluetooth getrennt (Status $result)")
            } else if (newState == BluetoothProfile.STATE_CONNECTED) {
                state = "Bluetooth verbunden, VERO-Dienst wird geprüft …"
                deadline = SystemClock.elapsedRealtime() + 10000
                if (!g.requestMtu(247)) if (!g.discoverServices()) disconnect("GATT-Dienstsuche fehlgeschlagen")
            }
        }
        override fun onMtuChanged(g: BluetoothGatt, value: Int, result: Int) = current(g) {
            if (result == BluetoothGatt.GATT_SUCCESS) mtu = value
            if (!g.discoverServices()) disconnect("GATT-Dienstsuche fehlgeschlagen")
        }
        override fun onServicesDiscovered(g: BluetoothGatt, result: Int) = current(g) {
            val service = g.getService(SERVICE)
            writer = service?.getCharacteristic(WRITE)
            val notify = service?.getCharacteristic(NOTIFY)
            val descriptor = notify?.getDescriptor(CCCD)
            if (result != BluetoothGatt.GATT_SUCCESS || writer == null || notify == null || descriptor == null) {
                disconnect("VERO-GATT-Dienst nicht gefunden")
            } else if (!g.setCharacteristicNotification(notify, true)) {
                disconnect("Benachrichtigungen nicht verfügbar")
            } else {
                @Suppress("DEPRECATION")
                descriptor.value = if (notify.properties and BluetoothGattCharacteristic.PROPERTY_NOTIFY != 0)
                    BluetoothGattDescriptor.ENABLE_NOTIFICATION_VALUE else BluetoothGattDescriptor.ENABLE_INDICATION_VALUE
                @Suppress("DEPRECATION")
                if (!g.writeDescriptor(descriptor)) disconnect("GATT-Abonnement fehlgeschlagen")
            }
        }
        override fun onDescriptorWrite(g: BluetoothGatt, descriptor: BluetoothGattDescriptor, result: Int) = current(g) {
            if (result != BluetoothGatt.GATT_SUCCESS) disconnect("GATT-Abonnement abgelehnt")
            else { deadline = 0; enqueue(VeroProtocol.INFO, byteArrayOf(3)); pump() }
        }
        override fun onCharacteristicWrite(g: BluetoothGatt, characteristic: BluetoothGattCharacteristic, result: Int) = current(g) {
            writing = false
            if (result != BluetoothGatt.GATT_SUCCESS) disconnect("Bluetooth-Schreibfehler $result")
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
        queue.add(Request(op, payload, reply))
    }
    private fun pump() {
        val link = classic
        val g = gatt
        val ch = writer
        if (link == null && (g == null || ch == null)) return
        if (waiting != null || writing || queue.isEmpty()) return
        val request = queue.removeFirst()
        if (request.op == VeroProtocol.SEND && !txEnabled) return
        waiting = request; writing = true; deadline = SystemClock.elapsedRealtime() + 5000
        if (link != null) {
            val accepted = link.write(VeroProtocol.command(request.op, request.payload)) { ok ->
                handler.post {
                    if (classic === link) {
                        writing = false
                        if (!ok) disconnect("RFCOMM Schreibfehler")
                        else {
                            if (waiting?.reply == false) { waiting = null; deadline = 0 }
                            else if (waiting == null) deadline = 0
                            pump()
                        }
                    }
                }
            }
            if (!accepted) disconnect("RFCOMM Schreibvorgang konnte nicht gestartet werden")
            return
        }
        if (g == null || ch == null) return
        @Suppress("DEPRECATION")
        ch.value = VeroProtocol.command(request.op, request.payload)
        ch.writeType = if (ch.properties and BluetoothGattCharacteristic.PROPERTY_WRITE != 0)
            BluetoothGattCharacteristic.WRITE_TYPE_DEFAULT else BluetoothGattCharacteristic.WRITE_TYPE_NO_RESPONSE
        @Suppress("DEPRECATION")
        if (!g.writeCharacteristic(ch)) disconnect("GATT Schreibvorgang konnte nicht gestartet werden")
    }
    private fun sendFrame(frame: ByteArray): Boolean {
        val s = status ?: return false
        if (!ready || !txEnabled || framePending || waiting != null || writing || queue.isNotEmpty() ||
            s.tx || s.rx || s.rssi != 0 || SystemClock.elapsedRealtime() - lastStatus > 6000) return false
        val limit = (mtu - 3 - 4 - 1).coerceIn(1, 200)
        VeroProtocol.fragments(frame, limit).forEach { enqueue(VeroProtocol.SEND, it) }
        framePending = true; pump(); return true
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
                14 -> { if (payload.size >= 14) {
                    rxHz = if (VeroProtocol.u(payload[13]) and 1 != 0)
                        VeroProtocol.number(payload,0,4)?.and(0x3fffffffL) else channelHz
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
            if (m.op == VeroProtocol.INFO || m.op == VeroProtocol.SEND) {
                disconnect("VERO-Kommando ${m.op} abgelehnt (${VeroProtocol.u(data[0])})"); return
            }
            pump(); return
        }
        val payload = data.copyOfRange(1,data.size)
        when (m.op) {
            VeroProtocol.INFO -> {
                val id = VeroProtocol.number(payload,1,2)?.toInt()
                val model = VeroProtocol.radioModel(id)
                if (model == null) { disconnect("Unbekannte VERO-Hardware: $id"); return }
                radioName = model
                ready = true; connecting = false; state = "$radioName · " + (if (classic != null) "Classic SPP" else "BLE") + " · Protokoll bestätigt"
                enqueue(VeroProtocol.SUBSCRIBE, byteArrayOf(1,2,14), false)
                enqueue(VeroProtocol.STATUS)
                enqueue(VeroProtocol.BATTERY,byteArrayOf(0,4)); lastBatteryPoll = SystemClock.elapsedRealtime()
            }
            VeroProtocol.STATUS -> updateStatus(payload)
            VeroProtocol.BATTERY -> if (payload.size >= 3 && VeroProtocol.u(payload[1]) == 4)
                battery = VeroProtocol.u(payload[2]).takeIf { it <= 100 }
            VeroProtocol.CHANNEL -> if (payload.size >= 9 && VeroProtocol.u(payload[0]) == lastChannel) {
                channelHz = VeroProtocol.number(payload,5,4)?.and(0x3fffffffL)?.takeIf { it > 0 }
                if (rxHz == null) rxHz = channelHz
            }
            VeroProtocol.SEND -> if (queue.none { it.op == VeroProtocol.SEND }) framePending = false
        }
        pump()
    }
    private fun updateStatus(payload: ByteArray) {
        val next = VeroProtocol.status(payload) ?: return
        status = next; lastStatus = SystemClock.elapsedRealtime()
        if (lastChannel != next.channel) {
            lastChannel = next.channel; channelHz = null; rxHz = null
            enqueue(VeroProtocol.CHANNEL, byteArrayOf(next.channel.toByte()))
        }
    }
    private fun incoming(payload: ByteArray) {
        val bytes = fragments.accept(payload) ?: return
        val frame = Ax25.decode(bytes) ?: return
        if (txEnabled) session.receive(frame)
        // Independently show monitored UI frames without pretending a session exists.
        if (frame.control and 0xef == 3 && frame.info.isNotEmpty())
            onRx(frame.from, "[UI an ${frame.to}] " + frame.info.toString(Charsets.UTF_8))
        syncSession()
    }
}
