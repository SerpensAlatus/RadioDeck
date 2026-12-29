package org.radiodeck.mobile

import java.util.Locale

/** Optional hardware capabilities. A missing measurement must never be shown as zero. */
data class RadioCapabilities(
    val connectedPacket: Boolean = false,
    val remoteMailbox: Boolean = false,
    val radioBattery: Boolean = false,
    val signalStrength: Boolean = false,
    val position: Boolean = false
)

data class TerminalLine(val from: String, val body: String, val timeMillis: Long)

/** Drivers own their actual link state. UI must not infer it from Bluetooth discovery. */
interface StationTransport {
    val label: String
    val capabilities: RadioCapabilities
    val connectedPeer: String?
    fun connect(peer: String): Boolean
    fun disconnect()
    fun send(text: String): List<TerminalLine>
}

fun normalizeCallsign(input: String): String? {
    val value = input.trim().uppercase(Locale.ROOT)
    val match = Regex("([A-Z0-9]{1,6})(?:-([0-9]{1,2}))?").matchEntire(value)
        ?: return null
    val ssid = match.groupValues[2].ifEmpty { "0" }.toIntOrNull() ?: return null
    if (ssid !in 0..15) return null
    return match.groupValues[1] + if (ssid == 0) "" else "-$ssid"
}

/** Local, deterministic simulation. No socket, TNC, or RF access. */
class DemoTransport(
    private val ownCall: () -> String,
    private val clock: () -> Long = System::currentTimeMillis
) : StationTransport {
    override val label = "Simulation"
    override val capabilities = RadioCapabilities(connectedPacket = true)
    override var connectedPeer: String? = null
        private set

    override fun connect(peer: String): Boolean {
        connectedPeer = normalizeCallsign(peer) ?: return false
        return true
    }

    override fun disconnect() { connectedPeer = null }

    override fun send(text: String): List<TerminalLine> {
        val peer = connectedPeer ?: return emptyList()
        val message = text.trim()
        if (message.isBlank()) return emptyList()
        val now = clock()
        return listOf(
            TerminalLine(ownCall(), message, now),
            TerminalLine(peer, "Demo-Echo: $message", now)
        )
    }
}
