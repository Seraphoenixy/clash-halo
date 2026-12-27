package com.clashhalo.vpn

import android.app.Notification
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.content.Context
import android.content.Intent
import android.net.VpnService
import android.os.Build
import android.os.Handler
import android.os.Looper
import android.os.ParcelFileDescriptor
import android.os.Process
import android.util.Log
import java.io.File
import java.util.concurrent.Executors
import org.json.JSONObject

enum class VpnState { Stopped, Starting, Started, Failed }

// 启停在同一个队列执行，切换节点时先释放上一条隧道。
class HaloVpnService : VpnService() {
    private val mainHandler = Handler(Looper.getMainLooper())
    private var tunPfd: ParcelFileDescriptor? = null
    private var loaded = false
    @Volatile private var generation = 0
    @Volatile private var state = VpnState.Stopped
    @Volatile private var message = "未连接"
    @Volatile private var updatedAt = 0L
    @Volatile private var foregroundStarted = false

    private external fun startNative(home: String, config: ByteArray, fd: Int): String?
    private external fun stopNative()

    override fun onCreate() {
        super.onCreate()
        createChannel()
    }

    override fun onStartCommand(intent: Intent?, flags: Int, startId: Int): Int {
        if (intent?.action == ACTION_STOP) {
            stopVpn()
            return START_NOT_STICKY
        }
        val request = ++generation
        publishState(VpnState.Starting, "正在启动 Mihomo")
        try {
            startForeground(NOTIFICATION_ID, buildNotification())
            foregroundStarted = true
        } catch (e: Exception) {
            stopVpn(e.message ?: "无法启动前台服务")
            return START_NOT_STICKY
        }
        executor.execute {
            if (request != generation) return@execute
            try {
                closeCore()
                check(prepare(this) == null) { "缺少 VPN 授权" }
                val dir = getDir("halo", MODE_PRIVATE)
                val content = File(dir, "config.json").readBytes()
                val inputs = JSONObject(String(content, Charsets.UTF_8)).getJSONArray("inbounds")
                val tun = (0 until inputs.length()).map { inputs.getJSONObject(it) }
                    .first { it.getString("type") == "tun" }
                if (!loaded) {
                    System.loadLibrary("mihomo")
                    loaded = true
                }
                val builder = Builder().setSession("Clash Halo")
                    .setMtu(tun.optInt("mtu", 1500)).setMetered(false)
                    .addAddress("198.18.0.1", 30)
                    .addAddress("fdfe:dcba:9876::1", 126)
                    .addRoute("0.0.0.0", 0).addRoute("::", 0)
                    .addDnsServer("198.18.0.2")
                val descriptor = builder.establish() ?: error("VPN 授权已撤销")
                tunPfd = descriptor
                val home = File(dir, "mihomo").apply { mkdirs() }
                startNative(home.absolutePath, content, descriptor.fd)?.let { error(it) }
                mainHandler.post {
                    if (request == generation) publishState(VpnState.Started, "已连接")
                }
            } catch (e: Throwable) {
                closeCore()
                mainHandler.post {
                    if (request == generation) stopVpn(e.message ?: "Mihomo 启动失败")
                }
            }
        }
        return START_STICKY
    }

    private fun closeCore() {
        if (loaded) runCatching { stopNative() }.onFailure { Log.w(TAG, "Mihomo 停止失败", it) }
        runCatching { tunPfd?.close() }
        tunPfd = null
    }

    private fun stopVpn(failure: String? = null) {
        generation++
        executor.execute { closeCore() }
        publishState(if (failure == null) VpnState.Stopped else VpnState.Failed,
            failure ?: "已停止", notify = false)
        if (foregroundStarted) stopForeground(STOP_FOREGROUND_REMOVE)
        foregroundStarted = false
        stopSelf()
    }

    override fun onRevoke() {
        mainHandler.post { stopVpn() }
    }

    override fun onDestroy() {
        generation++
        executor.execute { closeCore() }
        if (state == VpnState.Starting || state == VpnState.Started) {
            publishState(VpnState.Stopped, "已停止", notify = false)
        }
        super.onDestroy()
    }

    @Synchronized
    private fun publishState(next: VpnState, text: String, notify: Boolean = true) {
        state = next
        message = text
        updatedAt = System.currentTimeMillis()
        writeStateFile()
        if (notify && foregroundStarted) {
            runCatching { notificationManager().notify(NOTIFICATION_ID, buildNotification()) }
                .onFailure { Log.w(TAG, "update notification failed", it) }
        }
    }

    private fun writeStateFile() {
        try {
            val dir = getDir("halo", MODE_PRIVATE)
            val target = File(dir, STATE_FILE)
            val temp = File(dir, "$STATE_FILE.tmp")
            val json = JSONObject()
                .put("state", state.name)
                .put("message", message)
                .put("pid", Process.myPid())
                .put("updatedAt", updatedAt)
            temp.writeText(json.toString())
            if (!temp.renameTo(target)) {
                target.writeText(json.toString())
                temp.delete()
            }
        } catch (e: Exception) {
            Log.w(TAG, "writeStateFile failed", e)
        }
    }

    private fun notificationManager(): NotificationManager =
        getSystemService(Context.NOTIFICATION_SERVICE) as NotificationManager

    private fun createChannel() {
        if (Build.VERSION.SDK_INT < Build.VERSION_CODES.O) return
        val manager = getSystemService(Context.NOTIFICATION_SERVICE) as NotificationManager
        val channel = NotificationChannel(
            CHANNEL_ID,
            "Clash Halo VPN",
            NotificationManager.IMPORTANCE_LOW,
        ).apply { description = "显示 VPN 运行状态并提供停止入口" }
        manager.createNotificationChannel(channel)
    }

    private fun buildNotification(): Notification {
        val open = PendingIntent.getActivity(
            this,
            0,
            packageManager.getLaunchIntentForPackage(packageName)
                ?: Intent().setClassName(packageName, "com.clashhalo.halo.MainActivity")
                    .addFlags(Intent.FLAG_ACTIVITY_NEW_TASK),
            PendingIntent.FLAG_IMMUTABLE,
        )
        val stop = PendingIntent.getService(
            this,
            1,
            Intent(this, HaloVpnService::class.java).setAction(ACTION_STOP),
            PendingIntent.FLAG_IMMUTABLE,
        )
        return Notification.Builder(this, CHANNEL_ID)
            .setContentTitle("Clash Halo")
            .setContentText(
                when (state) {
                    VpnState.Started -> message.ifEmpty { "已连接" }
                    VpnState.Starting -> message.ifEmpty { "正在启动…" }
                    VpnState.Failed -> message.ifEmpty { "启动失败" }
                    VpnState.Stopped -> "未连接"
                },
            )
            .setSmallIcon(android.R.drawable.ic_lock_lock)
            .setContentIntent(open)
            .addAction(Notification.Action.Builder(null, "停止", stop).build())
            .setOnlyAlertOnce(true)
            .setOngoing(true)
            .build()
    }

    companion object {
        private const val TAG = "HaloVpn"
        const val ACTION_START = "com.clashhalo.vpn.START"
        const val ACTION_STOP = "com.clashhalo.vpn.STOP"
        const val CHANNEL_ID = "halo-vpn"
        const val NOTIFICATION_ID = 1001

        /** UI 进程读取的状态文件；与 config.json 同目录，仅本应用可读。 */
        const val STATE_FILE = "vpn-state.json"

        private val executor = Executors.newSingleThreadExecutor()
    }
}
