package org.radiodeck.mobile

/** Modulo-8, direct, one outstanding information frame (no digipeater routing).
 * The radio TNC adds flags/FCS. A local Bluetooth write is not a peer ACK. */
internal object Ax25 {
    data class Frame(val to: String, val from: String, val command: Boolean, val control: Int, val info: ByteArray)
    private fun address(call: String, last: Boolean, commandBit: Boolean): ByteArray {
        val normal = requireNotNull(normalizeCallsign(call))
        val fields = normal.split("-")
        val letters = fields[0].padEnd(6, ' ').map { (it.code shl 1).toByte() }.toByteArray()
        val ssid = fields.getOrNull(1)?.toInt() ?: 0
        return letters + byteArrayOf((0x60 or (ssid shl 1) or (if (last) 1 else 0) or (if (commandBit) 128 else 0)).toByte())
    }
    fun encode(to: String, from: String, control: Int, command: Boolean, info: ByteArray = byteArrayOf()): ByteArray {
        val hasPid = control and 1 == 0 || control and 0xef == 3
        return address(to, false, command) + address(from, true, !command) +
            byteArrayOf(control.toByte()) + (if (hasPid) byteArrayOf(0xf0.toByte()) else byteArrayOf()) + info
    }
    fun decode(raw: ByteArray): Frame? {
        if (raw.size !in 15..330) return null
        fun addr(offset: Int): String? {
            if (offset + 7 > raw.size) return null
            val call = (0..5).map { (VeroProtocol.u(raw[offset + it]) shr 1).toChar() }.joinToString("").trimEnd()
            return normalizeCallsign(call + "-" + ((VeroProtocol.u(raw[offset + 6]) shr 1) and 15))
        }
        val to = addr(0) ?: return null
        val from = addr(7) ?: return null
        if (VeroProtocol.u(raw[6]) and 1 != 0) return null
        var end = 14
        var last = VeroProtocol.u(raw[13]) and 1 != 0
        while (!last) {
            if (end + 7 >= raw.size || end >= 70) return null
            last = VeroProtocol.u(raw[end + 6]) and 1 != 0
            end += 7
        }
        if (end >= raw.size) return null
        val control = VeroProtocol.u(raw[end++])
        val hasPid = control and 1 == 0 || control and 0xef == 3
        if (hasPid && (end >= raw.size || VeroProtocol.u(raw[end++]) != 0xf0)) return null
        return Frame(to, from, VeroProtocol.u(raw[6]) and 128 != 0, control, raw.copyOfRange(end, raw.size))
    }
}

/** No outbound session without an explicit connection request from the operator.
 * Retries are bounded and session state is cleared on link loss. */
internal class Ax25Session(
    private val own: () -> String,
    private val transmit: (ByteArray) -> Boolean,
    private val onState: (String) -> Unit,
    private val onReceive: (String, String) -> Unit,
    private val onAck: (String) -> Unit,
    private val clock: () -> Long = android.os.SystemClock::elapsedRealtime
) {
    var peer: String? = null
        private set
    var connected = false
        private set
    var busy = false
        private set
    private var sendSeq = 0
    private var recvSeq = 0
    private var pending: ByteArray? = null
    private var pendingText: String? = null
    private var deadline = 0L
    private var tries = 0
    private var closing = false
    private val replies = ArrayDeque<ByteArray>()
    val hasTraffic: Boolean get() = pending != null || replies.isNotEmpty()
    private fun signal(s: String) = onState(s)
    private fun frame(c: Int, command: Boolean, info: ByteArray = byteArrayOf()) =
        Ax25.encode(requireNotNull(peer), own(), c, command, info)
    fun open(target: String): Boolean {
        if (peer != null) return false
        val call = normalizeCallsign(target) ?: return false
        if (call == own() || own() == "N0CALL") return false
        peer = call; connected = false; closing = false; sendSeq = 0; recvSeq = 0
        schedule(frame(0x3f, true), null)
        signal("SABM: warte auf TNC")
        return true
    }
    private fun schedule(frame: ByteArray, text: String?) {
        pending = frame; pendingText = text; tries = 0; deadline = clock(); busy = true
    }
    fun send(text: String): Boolean {
        val bytes = text.trim().toByteArray(Charsets.UTF_8)
        if (!connected || closing || busy || bytes.isEmpty() || bytes.size > 127) return false
        schedule(frame((recvSeq shl 5) or (sendSeq shl 1) or 0x10, true, bytes + byteArrayOf(13)), text.trim())
        signal("Nachricht wartet auf Funk-ACK")
        return true
    }
    fun close(): Boolean {
        if (!connected || busy) return false
        closing = true
        schedule(frame(0x53, true), null)
        signal("DISC: warte auf UA")
        return true
    }
    fun reset(reason: String) {
        peer = null; connected = false; busy = false; closing = false
        pending = null; pendingText = null; replies.clear(); signal(reason)
    }
    private fun ack(nr: Int) {
        if (pendingText != null && nr == ((sendSeq + 1) and 7)) {
            val text = pendingText!!
            sendSeq = nr; pending = null; pendingText = null; busy = false
            onAck(text); signal("Nachricht durch Gegenstation bestätigt")
        }
    }
    fun receive(f: Ax25.Frame) {
        if (f.to != own() || f.from != peer) return
        val c = f.control
        if (c and 3 == 3) {
            when (c and 0xef) {
                0x63 -> if (!f.command && pending != null) {
                    if (closing) reset("Verbindung getrennt")
                    else if (!connected) { connected = true; pending = null; busy = false; signal("AX.25 mit ${f.from} verbunden") }
                }
                0x0f -> reset("Gegenstation meldet DM")
                0x43 -> if (connected && f.command) {
                    val response = frame(0x63 or (c and 0x10), false)
                    reset("Gegenstation hat getrennt")
                    replies.add(response)
                }
                0x2f -> if (connected && f.command) {
                    sendSeq = 0; recvSeq = 0; pending = null; pendingText = null; busy = false
                    replies.add(frame(0x63 or (c and 0x10), false))
                }
            }
        } else if (connected) {
            val nr = (c shr 5) and 7
            ack(nr)
            if (c and 1 == 0) {
                val ns = (c shr 1) and 7
                if (ns == recvSeq) {
                    recvSeq = (recvSeq + 1) and 7
                    onReceive(f.from, f.info.toString(Charsets.UTF_8).trimEnd('\r', '\n'))
                }
                if (replies.size < 8) replies.add(frame((recvSeq shl 5) or 1 or (c and 0x10), false))
            } else if (c and 0x0f == 9 && pendingText != null) {
                deadline = clock()
            } else if (c and 0x0f == 5 && pendingText != null) {
                deadline = clock() + 7000
            } else if (f.command && c and 0x10 != 0 && replies.size < 8) {
                replies.add(frame((recvSeq shl 5) or 0x11, false))
            }
        }
    }
    fun tick() {
        if (replies.isNotEmpty()) { if (transmit(replies.first())) replies.removeFirst(); return }
        val frame = pending ?: return
        val now = clock()
        if (now < deadline) return
        if (tries >= 4) { reset("Keine Antwort der Gegenstation"); return }
        if (transmit(frame)) {
            tries++; deadline = now + 8000
            if (!connected) signal("SABM: an TNC übergeben · warte auf UA von $peer ($tries/4)")
        }
        else if (now - deadline > 20000) reset("TNC belegt oder nicht sendebereit")
    }
}
