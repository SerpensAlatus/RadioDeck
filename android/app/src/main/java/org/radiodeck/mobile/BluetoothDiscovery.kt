package org.radiodeck.mobile

import android.Manifest
import android.annotation.SuppressLint
import android.bluetooth.BluetoothManager
import android.bluetooth.le.ScanCallback
import android.bluetooth.le.ScanResult
import android.bluetooth.le.BluetoothLeScanner
import android.content.Context
import android.content.pm.PackageManager
import android.os.Build
import android.os.Handler
import android.os.Looper
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateListOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue

data class NearbyRadio(val name: String, val address: String, val bonded: Boolean)

class BluetoothDiscovery(private val context: Context) {
    val devices = mutableStateListOf<NearbyRadio>()
    var scanning by mutableStateOf(false)
        private set
    var status by mutableStateOf("Bluetooth-Geräte lokal suchen.")
        private set
    private val handler = Handler(Looper.getMainLooper())
    private var scanner: BluetoothLeScanner? = null
    private val timeout = Runnable { stop("Suche abgeschlossen.") }
    val permissions: Array<String>
        get() = if (Build.VERSION.SDK_INT >= 31) arrayOf(
            Manifest.permission.BLUETOOTH_CONNECT, Manifest.permission.BLUETOOTH_SCAN)
        else arrayOf(Manifest.permission.ACCESS_FINE_LOCATION)

    fun hasPermissions() = permissions.all {
        context.checkSelfPermission(it) == PackageManager.PERMISSION_GRANTED
    }

    fun denied() { status = "Bluetooth-Berechtigung fehlt. Simulation bleibt verfügbar." }

    @SuppressLint("MissingPermission")
    private val callback = object : ScanCallback() {
        override fun onScanResult(callbackType: Int, result: ScanResult) {
            handler.post {
                if (!scanning) return@post
                runCatching {
                    val device = result.device
                    val name = result.scanRecord?.deviceName ?: device.name ?: "Unbekanntes BLE-Gerät"
                    add(NearbyRadio(name, device.address,
                        device.bondState == android.bluetooth.BluetoothDevice.BOND_BONDED))
                }
            }
        }
        override fun onScanFailed(errorCode: Int) {
            handler.post { if (scanning) stop("BLE-Suche fehlgeschlagen (Code $errorCode).") }
        }
    }

    private fun add(device: NearbyRadio) {
        val index = devices.indexOfFirst { it.address == device.address }
        if (index == -1) devices.add(device) else devices[index] = device
    }

    @SuppressLint("MissingPermission")
    fun start() {
        if (!hasPermissions()) { denied(); return }
        stop()
        devices.clear()
        val adapter = context.getSystemService(BluetoothManager::class.java)?.adapter
        if (adapter == null) { status = "Kein Bluetooth-Adapter verfügbar."; return }
        try {
            if (!adapter.isEnabled) { status = "Bitte Bluetooth am Handy einschalten."; return }
            adapter.bondedDevices.forEach { device ->
                add(NearbyRadio(device.name ?: "Gekoppeltes Gerät", device.address, true))
            }
            scanner = adapter.bluetoothLeScanner
            if (scanner == null) { status = "Gekoppelte Geräte angezeigt. BLE nicht verfügbar."; return }
            scanning = true
            status = "Suche nach BLE-Geräten …"
            scanner?.startScan(callback)
            handler.postDelayed(timeout, 8_000)
        } catch (_: SecurityException) {
            stop("Bluetooth-Berechtigung fehlt.")
        } catch (_: IllegalStateException) {
            stop("Bluetooth derzeit nicht verfügbar.")
        }
    }

    @SuppressLint("MissingPermission")
    fun stop(message: String? = null) {
        handler.removeCallbacks(timeout)
        if (scanning) runCatching { scanner?.stopScan(callback) }
        scanning = false
        scanner = null
        if (message != null) status = message
    }
}
