package com.antigravity.mobile.data.service

import android.content.Context
import android.content.Intent
import android.os.Handler
import android.os.Looper
import android.widget.Toast
import com.antigravity.mobile.RearScreenActivity
import com.antigravity.mobile.ui.util.loc
import rikka.shizuku.Shizuku
import java.io.BufferedReader
import java.io.InputStreamReader

object RearScreenController {
    private const val REQUEST_CODE = 7014

    fun launch(context: Context) {
        val appContext = context.applicationContext
        if (!Shizuku.pingBinder()) {
            Toast.makeText(appContext, "请先启动 Shizuku，再点击开启背屏".loc, Toast.LENGTH_LONG).show()
            return
        }
        when (Shizuku.checkSelfPermission()) {
            android.content.pm.PackageManager.PERMISSION_GRANTED -> launchOnSecondaryDisplay(appContext)
            else -> {
                Shizuku.addRequestPermissionResultListener(permissionResultListener)
                pendingContext = appContext
                Shizuku.requestPermission(REQUEST_CODE)
            }
        }
    }

    @Volatile private var pendingContext: Context? = null

    private val permissionResultListener: Shizuku.OnRequestPermissionResultListener = Shizuku.OnRequestPermissionResultListener { requestCode, grantResult ->
        if (requestCode != REQUEST_CODE) return@OnRequestPermissionResultListener
        Shizuku.removeRequestPermissionResultListener(permissionResultListener)
        val context = pendingContext ?: return@OnRequestPermissionResultListener
        pendingContext = null
        if (grantResult == android.content.pm.PackageManager.PERMISSION_GRANTED) {
            launchOnSecondaryDisplay(context)
        } else {
            showMessage(context, "未获得 Shizuku 授权，无法启动背屏显示".loc)
        }
    }

    private fun launchOnSecondaryDisplay(context: Context) {
        Thread {
            val command = "am start --display 1 -n ${context.packageName}/com.antigravity.mobile.RearScreenActivity"
            val result = runCatching {
                val method = Shizuku::class.java.getDeclaredMethod(
                    "newProcess",
                    Array<String>::class.java,
                    Array<String>::class.java,
                    String::class.java
                ).apply { isAccessible = true }
                val process = method.invoke(null, arrayOf("sh", "-c", command), null, null) as Process
                try {
                    val output = BufferedReader(InputStreamReader(process.inputStream)).readText()
                    val errors = BufferedReader(InputStreamReader(process.errorStream)).readText()
                    val exitCode = process.waitFor()
                    Triple(exitCode, output, errors)
                } finally {
                    process.destroy()
                }
            }
            Handler(Looper.getMainLooper()).post {
                result.onFailure {
                    showMessage(context, "无法启动背屏：请确认 Shizuku 正在运行".loc)
                }.onSuccess { (exitCode, output, errors) ->
                    if (exitCode != 0 || output.contains("Error", ignoreCase = true) || errors.isNotBlank()) {
                        showMessage(context, "启动副屏失败，请确认设备支持小米妙享背屏".loc)
                        context.startActivity(Intent(context, RearScreenActivity::class.java).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK))
                    }
                }
            }
        }.start()
    }

    private fun showMessage(context: Context, message: String) {
        Handler(Looper.getMainLooper()).post {
            Toast.makeText(context, message, Toast.LENGTH_LONG).show()
        }
    }
}
