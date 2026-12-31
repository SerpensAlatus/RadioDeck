package org.radiodeck.mobile

import java.io.ByteArrayOutputStream

/** Independently implemented from the documented Benshi command and TNC formats.
 * https://ylianst.github.io/HTCommanderSite/blogs/radio-command-protocol.html */
internal object VeroProtocol {
    const val INFO = 4
    const val BATTERY = 5
    const val SUBSCRIBE = 6
    const val EVENT = 9
    const val SETTINGS = 10
    const val WRITE_SETTINGS = 11
    const val WRITE_CHANNEL = 14
    const val CHANNEL = 13
    const val STATUS = 20
    const val SEND = 31
    const val FREQ_SET = 35
    const val FREQ_GET = 36
    const val RX = 57
    fun u(b: Byte) = b.toInt() and 255
    fun command(op: Int, payload: ByteArray = byteArrayOf()) =
        byteArrayOf(0, 2, (op shr 8).toByte(), op.toByte()) + payload
    data class Message(val op: Int, val reply: Boolean, val data: ByteArray)
    fun parse(frame: ByteArray): Message? {
        if (frame.size < 4 || u(frame[0]) != 0 || u(frame[1]) != 2) return null
        val op = (u(frame[2]) shl 8) or u(frame[3])
        return Message(op and 0x7fff, op and 0x8000 != 0, frame.copyOfRange(4, frame.size))
    }
    fun number(data: ByteArray, offset: Int, size: Int): Long? {
        if (offset < 0 || size !in 1..4 || data.size < offset + size) return null
        var n = 0L
        repeat(size) { n = (n shl 8) or u(data[offset + it]).toLong() }
        return n
    }
    fun radioModel(productId: Int?): String? = when (productId) {
        1 -> "VR-N7500"
        // 0x0103 was reported by the paired VR-N76 in the alpha.4 hardware test.
        2, 0x0103 -> "VR-N76"
        else -> null
    }
    data class Status(val tx: Boolean, val rx: Boolean, val rssi: Int, val channel: Int, val region: Int, val selectedVfo: Int)
    fun status(data: ByteArray): Status? {
        if (data.size < 4) return null
        val a = u(data[0]); val b = u(data[1]); val c = u(data[2]); val d = u(data[3])
        return Status(a and 0x40 != 0, a and 0x10 != 0, c shr 4,
            ((d and 0x3c) shl 2) or (b shr 4), ((c and 15) shl 2) or (d shr 6), (a shr 2) and 3)
    }
    data class TuningSettings(val channelA: Int, val channelB: Int)
    fun tuningSettings(data: ByteArray): TuningSettings? {
        if (data.size < 10) return null
        return TuningSettings((u(data[0]) shr 4) or (u(data[9]) and 0xf0),
            (u(data[0]) and 0x0f) or ((u(data[9]) and 0x0f) shl 4))
    }
    fun parseSimplexMhz(input: String): Long? = runCatching {
        val hz = input.trim().replace(',', '.').toBigDecimal().movePointRight(6).longValueExact()
        hz.takeIf { it in 144000000L..145999999L || it in 430000000L..439999999L }
    }.getOrNull()
    fun directSimplex(hz: Long): ByteArray? {
        if (hz !in 144000000L..145999999L && hz !in 430000000L..439999999L) return null
        val b = ByteArray(16)
        for (off in listOf(0, 4)) repeat(4) { i -> b[off+i] = (hz shr ((3-i)*8)).toByte() }
        // FM, simplex, no subaudio, ordinary frequency mode (not satellite tracking).
        b[14] = 0x61; b[15] = 0xa8.toByte()
        return b
    }
    data class FrequencyMode(val active: Boolean, val rx: Long?, val tx: Long?)
    fun frequencyMode(data: ByteArray): FrequencyMode? {
        if (data.size < 14) return null
        return FrequencyMode(u(data[13]) != 0,
            number(data, 0, 4)?.and(0x3fffffffL)?.takeIf { it > 0 },
            number(data, 4, 4)?.and(0x3fffffffL)?.takeIf { it > 0 })
    }
    fun keypadSlot(settings: TuningSettings, channelCount: Int): Int? {
        if (channelCount !in 1..252) return null
        return if (settings.channelA in channelCount..253) settings.channelA else 252
    }
    fun simplexVfoRecord(record: ByteArray, slot: Int, channelCount: Int, hz: Long): ByteArray? {
        if (channelCount !in 1..252 || slot !in channelCount..253 ||
            record.size < 25 || u(record[0]) != slot || u(record[14]) and 0x80 != 0 ||
            (hz !in 144000000L..145999999L && hz !in 430000000L..439999999L)) return null
        // Preserve the radio's other flags, power, bandwidth, lock and name; never edit a regular memory.
        val next = record.copyOf(25)
        for (off in listOf(1, 5)) repeat(4) { i -> next[off+i] = (hz shr ((3-i)*8)).toByte() }
        for (i in 9..12) next[i] = 0 // Simplex FM without access tones.
        return next
    }
    fun selectVfoA(raw: ByteArray, slot: Int, channelCount: Int): ByteArray? {
        if (raw.size < 10 || channelCount !in 1..252 || slot !in channelCount..253) return null
        val next = raw.copyOf()
        next[0] = ((u(raw[0]) and 0x0f) or ((slot and 15) shl 4)).toByte()
        next[9] = ((u(raw[9]) and 0x0f) or (slot and 0xf0)).toByte()
        // Stop scan and focus A if dual watch was already enabled. Preserve all unrelated bits.
        val existingMode = (u(raw[1]) shr 4) and 3
        next[1] = ((u(raw[1]) and 0x4f) or (if (existingMode != 0) 0x10 else 0)).toByte()
        return next
    }
    fun readbackMatches(record: ByteArray, slot: Int, hz: Long): Boolean =
        record.size >= 25 && u(record[0]) == slot && number(record, 1, 4) == hz &&
            number(record, 5, 4) == hz && (9..12).all { u(record[it]) == 0 }
    fun transmitChannel(status: Status, settings: TuningSettings?): Int? {
        // The RX channel may come from the other VFO in dual watch.
        val selected = when (status.selectedVfo) {
            0 -> settings?.channelA ?: status.channel
            1 -> settings?.channelA
            2 -> settings?.channelB
            else -> null
        }
        // Never silently send on a different channel than the displayed RX channel.
        return selected?.takeIf { it == status.channel && it in 0..253 }
    }
    fun fragments(frame: ByteArray, limit: Int, channel: Int? = null): List<ByteArray> {
        require(frame.isNotEmpty() && frame.size <= 330 && limit in 1..240)
        require((frame.size + limit - 1) / limit <= 64)
        require(channel == null || channel in 0..255)
        return frame.asList().chunked(limit).mapIndexed { i, chunk ->
            val last = (i + 1) * limit >= frame.size
            val control = i or (if (last) 0x80 else 0) or (if (channel != null) 0x40 else 0)
            byteArrayOf(control.toByte()) + chunk.toByteArray() +
                (channel?.let { byteArrayOf(it.toByte()) } ?: byteArrayOf())
        }
    }
    class Fragments {
        private var next = 0
        private val buffer = ByteArrayOutputStream()
        fun clear() { next = 0; buffer.reset() }
        fun accept(payload: ByteArray): ByteArray? {
            if (payload.isEmpty()) { clear(); return null }
            val flags = u(payload[0])
            val id = flags and 63
            val end = payload.size - if (flags and 64 != 0) 1 else 0
            if (id == 0) clear()
            if (id != next || end < 1 || buffer.size() + end - 1 > 330) { clear(); return null }
            buffer.write(payload, 1, end - 1)
            next++
            if (flags and 128 == 0) return null
            return buffer.toByteArray().also { clear() }
        }
    }
}
