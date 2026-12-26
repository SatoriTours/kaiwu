package cn.kaiwu.workbench

import android.content.Context
import android.content.Intent
import android.content.pm.PackageManager
import androidx.core.net.toUri
import android.provider.Settings
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.platform.LocalContext
import androidx.core.content.FileProvider
import java.io.File
import java.security.MessageDigest
import java.util.concurrent.TimeUnit
import kotlinx.coroutines.*
import kotlinx.serialization.json.*
import okhttp3.*

private const val repo = "SatoriTours/kaiwu"
private const val apkLimit = 128L * 1024 * 1024
private val updates = OkHttpClient.Builder().followSslRedirects(false)
    .callTimeout(120, TimeUnit.SECONDS).build()

internal data class Update(val tag: String, val code: Int, val apk: String, val hash: String) {
    val url get() = "https://github.com/$repo/releases/download/$tag/$apk"
}

internal fun release(json: JsonObject, dev: Boolean, current: Int): Update? {
    val tag = json.str("tag_name")
    require(json.str("draft") == "false" && json.str("prerelease") == dev.toString())
    require(if (dev) tag == "dev" else tag.matches(Regex("""v\d+\.\d+\.\d+""")))
    val code = json.str("body").lines().single { it.startsWith("versionCode=") }.substringAfter('=').trim().toInt()
    if (code <= current) return null
    val apk = if (dev) "kaiwu-dev.apk" else "kaiwu.apk"
    val asset = json.rows("assets").single { it.str("name") == apk }
    val hash = asset.str("digest")
    require(Regex("sha256:[a-f0-9]{64}").matches(hash))
    return Update(tag, code, apk, hash.removePrefix("sha256:"))
}

private fun checkForUpdate(): Update? {
    val path = if (BuildConfig.DEV_CHANNEL) "tags/dev" else "latest"
    val request = Request.Builder().url("https://api.github.com/repos/$repo/releases/$path").build()
    return updates.newCall(request).execute().use { response ->
        check(response.isSuccessful)
        val source = requireNotNull(response.body).source()
        require(!source.request(2 * 1024 * 1024))
        release(Json.parseToJsonElement(source.readUtf8()).jsonObject, BuildConfig.DEV_CHANNEL, BuildConfig.VERSION_CODE)
    }
}

@Suppress("DEPRECATION")
private suspend fun download(context: Context, update: Update): File {
    val dir = File(context.cacheDir, "updates").apply { mkdirs() }
    val apk = File.createTempFile("download", ".apk", dir)
    try {
        val digest = MessageDigest.getInstance("SHA-256")
        updates.newCall(Request.Builder().url(update.url).build()).execute().use { response ->
            check(response.isSuccessful)
            val input = requireNotNull(response.body).byteStream()
            apk.outputStream().use { out ->
                val buffer = ByteArray(32768)
                var received = 0L
                while (true) {
                    currentCoroutineContext().ensureActive()
                    val count = input.read(buffer)
                    if (count < 0) break
                    received += count
                    require(received <= apkLimit)
                    digest.update(buffer, 0, count)
                    out.write(buffer, 0, count)
                }
            }
        }
        require(digest.digest().joinToString("") { "%02x".format(it) } == update.hash)
        val pm = context.packageManager
        val flags = PackageManager.GET_SIGNING_CERTIFICATES
        val info = requireNotNull(pm.getPackageArchiveInfo(apk.path, flags))
        require(info.packageName == context.packageName && info.longVersionCode == update.code.toLong())
        val current = requireNotNull(pm.getPackageInfo(context.packageName, flags).signingInfo).apkContentsSigners
        require(current.isNotEmpty() && current.contentEquals(requireNotNull(info.signingInfo).apkContentsSigners))
        val target = File(dir, "kaiwu.apk")
        check(apk.renameTo(target))
        return target
    } finally { apk.delete() }
}

@Composable
internal fun UpdateButton() {
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    var message by remember { mutableStateOf("") }
    var update by remember { mutableStateOf<Update?>(null) }
    var busy by remember { mutableStateOf(false) }
    var needPermission by remember { mutableStateOf(false) }
    fun install(item: Update) {
        busy = true
        message = "正在下载并验证安装包…"
        scope.launch {
            try {
                val file = withContext(Dispatchers.IO) { download(context, item) }
                val uri = FileProvider.getUriForFile(context, context.packageName + ".updates", file)
                context.startActivity(Intent(Intent.ACTION_VIEW).setDataAndType(uri, "application/vnd.android.package-archive")
                    .addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION))
                message = ""
            } catch (e: CancellationException) {
                throw e
            } catch (_: Exception) {
                message = "下载或安装校验失败，已保留当前版本。"
            } finally { update = null; busy = false }
        }
    }
    TextButton({
        busy = true
        message = "正在检查更新…"
        scope.launch {
            try {
                update = withContext(Dispatchers.IO) { checkForUpdate() }
                message = update?.let { "发现新版本 " + it.tag + "（" + it.code + "）。下载后将打开系统安装页面。" } ?: "已是最新版本。"
            } catch (e: CancellationException) {
                throw e
            } catch (_: Exception) {
                message = "无法核实新版本，请稍后再试。"
            } finally { busy = false }
        }
    }, enabled = !busy) { Text("检查更新") }
    if (message.isNotEmpty()) {
        fun dismiss() { if (!busy) { update = null; message = ""; needPermission = false } }
        AlertDialog(::dismiss, title = { Text("开悟 · " + BuildConfig.VERSION_NAME) },
            text = { Text(message) },
            confirmButton = {
                update?.let { item ->
                    TextButton({
                        if (context.packageManager.canRequestPackageInstalls()) install(item)
                        else if (needPermission) {
                            runCatching { context.startActivity(Intent(Settings.ACTION_MANAGE_UNKNOWN_APP_SOURCES, ("package:" + context.packageName).toUri())) }
                                .onFailure { message = "请在系统设置中允许此应用安装更新。" }
                            needPermission = false
                        } else {
                            message = "请先允许开悟安装应用，返回后再次确认下载。"
                            needPermission = true
                        }
                    }, enabled = !busy) { Text(if (needPermission) "打开设置" else "下载并安装") }
                }
            },
            dismissButton = { if (!busy) TextButton(::dismiss) { Text(if (update == null) "知道了" else "取消") } })
    }
}
