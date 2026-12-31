package org.radiodeck.mobile

import java.io.ByteArrayOutputStream

/** Independently implemented from the documented Benshi command and TNC formats.
 * https://ylianst.github.io/HTCommanderSite/blogs/radio-command-protocol.html */
internal object VeroProtocol {
    const val INFO = 4
    const val BATTERY = 5
    const val SUBSCRIBE = 6
    const val EVENT = 9
    const val CHANNEL = 13
    const val STATUS = 20
    const val SEND = 31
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
    data class Status(val tx: Boolean, val rx: Boolean, val rssi: Int, val channel: Int, val region: Int)
    fun status(data: ByteArray): Status? {
        if (data.size < 4) return null
        val a = u(data[0]); val b = u(data[1]); val c = u(data[2]); val d = u(data[3])
        return Status(a and 0x40 != 0, a and 0x10 != 0, c shr 4,
            ((d and 0x3c) shl 2) or (b shr 4), ((c and 15) shl 2) or (d shr 6))
    }
    fun fragments(frame: ByteArray, limit: Int): List<ByteArray> {
        require(frame.isNotEmpty() && frame.size <= 330 && limit in 1..240)
        require((frame.size + limit - 1) / limit <= 64)
        return frame.asList().chunked(limit).mapIndexed { i, chunk ->
            val last = (i + 1) * limit >= frame.size
            byteArrayOf((i or if (last) 0x80 else 0).toByte()) + chunk.toByteArray()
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
