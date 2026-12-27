package com.clashhalo.halo

import android.app.Activity
import android.app.ActivityManager
import android.content.Intent
import android.net.VpnService
import androidx.activity.result.ActivityResult
import app.tauri.annotation.ActivityCallback
import app.tauri.annotation.Command
import app.tauri.annotation.TauriPlugin
import app.tauri.plugin.Invoke
import app.tauri.plugin.JSObject
import app.tauri.plugin.Plugin
import com.clashhalo.vpn.HaloVpnService
import java.io.File

@TauriPlugin
class VpnPlugin(private val host: Activity) : Plugin(host) {
    private val dir get() = host.getDir("halo", 0)
    private fun reply(invoke: Invoke, key: String, value: Any) {
        invoke.resolve(JSObject().apply { put(key, value) })
    }

    @Command fun directory(invoke: Invoke) = reply(invoke, "path", host.getDir("halo-data", 0).absolutePath)

    @Command fun status(invoke: Invoke) {
        val file = File(dir, HaloVpnService.STATE_FILE)
        val state = runCatching { JSObject(file.readText()) }.getOrDefault(JSObject())
        if (state.optString("state") in listOf("Started", "Starting")) {
            val pid = state.optInt("pid")
            val alive = host.getSystemService(ActivityManager::class.java)
                .runningAppProcesses?.any { it.pid == pid && it.processName == host.packageName + ":vpn" }
            if (alive == false) state.put("state", "Stopped")
        }
        invoke.resolve(state)
    }

    @Command fun start(invoke: Invoke) {
        val permission = VpnService.prepare(host)
        if (permission != null) startActivityForResult(invoke, permission, "approved")
        else enable(invoke)
    }

    @ActivityCallback fun approved(invoke: Invoke, result: ActivityResult) {
        if (result.resultCode == Activity.RESULT_OK) enable(invoke)
        else invoke.reject("未获得 VPN 授权")
    }

    private fun enable(invoke: Invoke) {
        runCatching {
            val config = invoke.getArgs().getString("config")
            require(config.isNotEmpty())
            val tmp = File(dir, "config.tmp")
            tmp.writeText(config)
            check(tmp.renameTo(File(dir, "config.json")))
            val time = System.currentTimeMillis()
            host.startForegroundService(Intent(host, HaloVpnService::class.java).setAction(HaloVpnService.ACTION_START))
            reply(invoke, "at", time)
        }.onFailure { invoke.reject(it.message ?: "VPN 启动失败") }
    }

    @Command fun stop(invoke: Invoke) {
        runCatching {
            host.startService(Intent(host, HaloVpnService::class.java).setAction(HaloVpnService.ACTION_STOP))
            invoke.resolve(JSObject())
        }.onFailure { invoke.reject(it.message ?: "VPN 停止失败") }
    }

    @Command fun backup(invoke: Invoke) {
        val save = invoke.getArgs().has("content")
        val intent = Intent(if (save) Intent.ACTION_CREATE_DOCUMENT else Intent.ACTION_OPEN_DOCUMENT)
            .addCategory(Intent.CATEGORY_OPENABLE).setType(if (save) "application/octet-stream" else "*/*")
        if (save) intent.putExtra(Intent.EXTRA_TITLE, "Clash-Halo-" + System.currentTimeMillis() + ".chb")
        startActivityForResult(invoke, intent, "selected")
    }

    @ActivityCallback fun selected(invoke: Invoke, result: ActivityResult) {
        val uri = result.data?.data
        if (uri == null || result.resultCode != Activity.RESULT_OK) { invoke.reject("文件选择已取消"); return }
        Thread {
            runCatching {
                val args = invoke.getArgs()
                if (args.has("content")) {
                    checkNotNull(host.contentResolver.openOutputStream(uri, "wt")).use {
                        it.write(args.getString("content").toByteArray())
                    }
                    reply(invoke, "saved", true)
                } else {
                    val text = checkNotNull(host.contentResolver.openInputStream(uri)).bufferedReader().use { it.readText() }
                    reply(invoke, "content", text)
                }
            }.onFailure { invoke.reject(it.message ?: "文件读写失败") }
        }.start()
    }
}
