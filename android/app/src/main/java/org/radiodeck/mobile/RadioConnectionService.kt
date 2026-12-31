package org.radiodeck.mobile

import android.app.Notification
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.app.Service
import android.content.Context
import android.content.Intent
import android.content.pm.ServiceInfo
import android.os.Build
import android.os.IBinder

/** A user-initiated connected-device foreground service keeps the running
 * Bluetooth controller alive in this process when its activity is not visible.
 * The controller is still closed on explicit disconnect or ViewModel clear.
 * Never restart or transmit automatically after a process death. */
class RadioConnectionService : Service() {
    companion object {
        private const val CHANNEL = "radiodeck_bluetooth"
        private const val ID = 7500
        private var controller: VeroBluetooth? = null
        private var generation = 0L

        internal fun start(context: Context, radio: VeroBluetooth): Boolean {
            controller = radio
            generation++
            return runCatching {
                context.startForegroundService(Intent(context, RadioConnectionService::class.java))
                true
            }.getOrElse {
                if (controller === radio) controller = null
                false
            }
        }

        internal fun stop(context: Context, radio: VeroBluetooth) {
            if (controller !== radio) return
            controller = null
            runCatching { context.stopService(Intent(context, RadioConnectionService::class.java)) }
        }
    }

    private var attached: VeroBluetooth? = null
    private var attachedGeneration = -1L
    override fun onBind(intent: Intent?): IBinder? = null

    override fun onStartCommand(intent: Intent?, flags: Int, startId: Int): Int {
        val radio = controller
        attached = radio
        attachedGeneration = generation
        val manager = getSystemService(NotificationManager::class.java)
        manager.createNotificationChannel(NotificationChannel(CHANNEL, "RadioDeck Bluetooth", NotificationManager.IMPORTANCE_LOW))
        val launch = PendingIntent.getActivity(this, 0,
            Intent(this, MainActivity::class.java).addFlags(Intent.FLAG_ACTIVITY_SINGLE_TOP or Intent.FLAG_ACTIVITY_CLEAR_TOP),
            PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT)
        val notification = Notification.Builder(this, CHANNEL)
            .setSmallIcon(android.R.drawable.stat_notify_sync)
            .setContentTitle("RadioDeck · Funkgerät")
            .setContentText("Bluetooth-Verbindung wird gehalten")
            .setOngoing(true)
            .setContentIntent(launch)
            .build()
        try {
            if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.Q)
                startForeground(ID, notification, ServiceInfo.FOREGROUND_SERVICE_TYPE_CONNECTED_DEVICE)
            else startForeground(ID, notification)
            if (radio == null) stopSelf()
        } catch (_: Exception) {
            if (controller === radio && attachedGeneration == generation) controller = null
            radio?.backgroundServiceUnavailable()
            stopSelf()
        }
        return START_NOT_STICKY
    }

    override fun onDestroy() {
        val radio = attached
        if (radio != null && controller === radio && attachedGeneration == generation) {
            controller = null
            radio.backgroundServiceUnavailable()
        }
        attached = null
        super.onDestroy()
    }
}
