package cn.kaiwu.workbench

import android.app.Application
import android.database.sqlite.SQLiteDatabase
import android.database.sqlite.SQLiteOpenHelper
import androidx.compose.runtime.*
import androidx.lifecycle.AndroidViewModel
import androidx.lifecycle.viewModelScope
import cn.kaiwu.shared.*
import java.util.UUID
import java.util.concurrent.TimeUnit
import kotlinx.coroutines.*
import kotlinx.serialization.json.*
import okhttp3.*
import okhttp3.HttpUrl.Companion.toHttpUrl
import okhttp3.MediaType.Companion.toMediaType
import okhttp3.RequestBody.Companion.toRequestBody

internal fun origin(input: String): String {
    val url = input.trim().toHttpUrl()
    require(url.scheme == "http" && url.port != 80 && url.username.isEmpty() && url.password.isEmpty() &&
        url.encodedPath == "/" && url.query == null && url.fragment == null)
    val ip = url.host.split('.').mapNotNull { it.toIntOrNull() }
    require(url.host == "localhost" || (ip.size == 4 && ip.all { it in 0..255 } &&
        url.host == ip.joinToString(".") && (ip[0] in listOf(10, 127) ||
        (ip[0] == 192 && ip[1] == 168) || (ip[0] == 172 && ip[1] in 16..31) ||
        (ip[0] == 100 && ip[1] in 64..127))))
    return url.toString().removeSuffix("/")
}

private class Settings(app: Application) : SQLiteOpenHelper(app, "settings.db", null, 1) {
    override fun onCreate(db: SQLiteDatabase) = db.execSQL("CREATE TABLE server (id INTEGER PRIMARY KEY, address TEXT NOT NULL)")
    override fun onUpgrade(db: SQLiteDatabase, old: Int, new: Int) = Unit
    fun load() = readableDatabase.rawQuery("SELECT address FROM server WHERE id=1", null).use {
        if (it.moveToFirst()) it.getString(0) else ""
    }
    fun save(address: String) = writableDatabase.execSQL("INSERT OR REPLACE INTO server VALUES (1,?)", arrayOf(address))
}

internal data class Pending(val id: String, val body: JsonObject) {
    fun frame(lookup: Boolean = false) = buildJsonObject {
        put("id", id)
        put("method", if (lookup) "operations/$id" else "commands")
        if (!lookup) put("body", body)
    }.toString()
}

class Connection(app: Application) : AndroidViewModel(app) {
    private val settings = Settings(app)
    private val http = OkHttpClient.Builder().followRedirects(false).retryOnConnectionFailure(false)
        .proxy(java.net.Proxy.NO_PROXY).callTimeout(20, TimeUnit.SECONDS).build()
    private var cookie = ""
    private var socket: WebSocket? = null
    private var generation = 0
    private var visible = false
    private var timeout: Job? = null
    private var pending: Pending? = null
    var address by mutableStateOf("")
    var online by mutableStateOf(false)
    var busy by mutableStateOf(false)
    var signedIn by mutableStateOf(false)
    var error by mutableStateOf("")
    var board by mutableStateOf<Board?>(null)
    var unknown by mutableStateOf(false)
    val drafts = mutableStateMapOf<String, String>()

    init {
        viewModelScope.launch {
            val saved = withContext(Dispatchers.IO) { runCatching { settings.load() }.getOrDefault("") }
            if (address.isEmpty()) address = saved
        }
    }

    private fun request(path: String) = Request.Builder().url("$address/api/$path")
        .header("Origin", address).header("X-Kaiwu-Client", "web")
        .apply { if (cookie.isNotEmpty()) header("Cookie", cookie) }

    fun login(token: String) {
        if (busy || signedIn) return
        address = runCatching { origin(address) }.getOrElse {
            error = "请填写 http://内网地址:端口"
            return
        }
        busy = true
        error = ""
        val body = buildJsonObject { put("token", token) }.toString()
        val login = request("login").post(body.toRequestBody("application/json".toMediaType())).build()
        viewModelScope.launch {
            try {
                val (status, session) = withContext(Dispatchers.IO) {
                    http.newCall(login).execute().use { it.code to it.header("Set-Cookie")?.substringBefore(';') }
                }
                if (status != 200 || session == null || !session.matches(Regex("kaiwu_session=[a-f0-9]{64}"))) {
                    error = when (status) {
                        401 -> "访问令牌无效"
                        429 -> "尝试过多，请稍后登录"
                        else -> "登录失败（HTTP $status），请核对服务器地址"
                    }
                    return@launch
                }
                cookie = session
                signedIn = true
                connect()
                val saved = address
                withContext(Dispatchers.IO) { runCatching { settings.save(saved) } }
            } catch (_: java.io.IOException) {
                error = "连接失败，请检查局域网或 VPN"
            } finally { busy = false }
        }
    }

    fun logout() {
        val req = request("logout").post("{}".toRequestBody("application/json".toMediaType())).build()
        clear("")
        busy = true
        viewModelScope.launch {
            val revoked = withContext(Dispatchers.IO) {
                runCatching { http.newCall(req).execute().use { it.isSuccessful } }.getOrDefault(false)
            }
            if (!revoked) error = "本机已退出，服务器端会话撤销未确认"
            busy = false
        }
    }

    private fun clear(reason: String) {
        detach()
        signedIn = false
        board = null
        cookie = ""
        drafts.clear()
        pending = null
        unknown = false
        busy = false
        error = reason
    }

    fun foreground(active: Boolean) {
        visible = active
        if (active && signedIn) connect()
        if (!active) detach()
    }

    private fun detach() {
        generation++
        socket?.cancel()
        socket = null
        online = false
        timeout?.cancel()
        if (pending != null) {
            busy = false
            unknown = true
            error = "操作回执未知，连接恢复后将查询，未重发"
        }
    }

    fun connect() {
        if (!visible || !signedIn) return
        detach()
        val current = generation
        val decoder = Stream()
        fun post(action: () -> Unit) {
            viewModelScope.launch { if (current == generation) action() }
        }
        if (pending == null) error = "正在同步…"
        socket = http.newWebSocket(request("socket").build(), object : WebSocketListener() {
            override fun onOpen(webSocket: WebSocket, response: Response) {
                webSocket.send("""{"id":"sync","method":"sync","body":{"after":0}}""")
            }

            override fun onMessage(webSocket: WebSocket, text: String) {
                try {
                    val value = Json.parseToJsonElement(text).jsonObject
                    if (value.str("type") == "reply") {
                        post { reply(value) }
                        return
                    }
                    val updated = decoder.accept(value) ?: return
                    post {
                        board = updated
                        if (!online) {
                            online = true
                            error = ""
                            if (pending != null) lookup()
                        }
                    }
                } catch (_: Exception) {
                    post { detach(); error = "同步帧无效，请重新连接" }
                }
            }

            override fun onClosing(webSocket: WebSocket, code: Int, reason: String) = lost(code)
            override fun onFailure(webSocket: WebSocket, t: Throwable, response: Response?) = lost(response?.code)
            private fun lost(code: Int?) = post {
                if (code == 1008 || code == 401) clear("会话已过期，请重新登录")
                else {
                    detach()
                    if (!unknown) error = "连接中断，服务器任务不受影响"
                }
            }
        })
    }

    fun submit(kind: String, project: String, task: Task? = null, topic: String = "", text: String = "") {
        val current = board ?: return
        if (busy || pending != null || !online || (task != null && task !in current.tasks)) return
        val id = UUID.randomUUID().toString()
        val command = buildJsonObject {
            put("operationId", id)
            put("type", kind)
            put("projectId", project)
            put("revision", current.revision)
            put("structureRevision", current.structure)
            if (task != null) {
                put("taskId", task.id)
                put("conversationId", task.conversation)
            }
            when (kind) {
                "add_task" -> { put("topicId", topic); put("request", text) }
                "send_message" -> put("text", text)
                "confirm_result" -> put("roundId", requireNotNull(task?.confirmId))
            }
        }
        val op = Pending(id, command)
        if (op.frame().toByteArray().size > 64 * 1024) {
            error = "内容太长，请缩短后发送"
            return
        }
        pending = op
        transmit(op, false)
    }

    fun lookup() {
        if (!busy && online) pending?.let { transmit(it, true) }
    }

    private fun transmit(op: Pending, lookup: Boolean) {
        busy = true
        error = ""
        unknown = lookup
        if (socket?.send(op.frame(lookup)) != true) { detach(); return }
        timeout = viewModelScope.launch {
            delay(30000)
            if (op == pending) {
                busy = false
                unknown = true
                error = "未收到回执，请查询操作结果"
            }
        }
    }

    private fun reply(value: JsonObject) {
        val status = value.str("status").toIntOrNull() ?: 500
        if (status == 401) { clear("会话已失效"); return }
        if (value.str("id") == "sync") {
            if (status != 200) { detach(); error = "同步失败" }
            return
        }
        val op = pending ?: return
        if (value.str("id") != op.id) return
        timeout?.cancel()
        busy = false
        val data = value.obj("data")
        if (status == 500 || (unknown && status !in 200..299)) {
            unknown = true
            error = "尚无法确认操作结果，请核对工作台记录"
            return
        }
        pending = null
        unknown = false
        if (status !in 200..299) {
            error = data.obj("error").str("message").ifBlank { "操作未完成，请重新核对" }
            return
        }
        val key = if (op.body.str("type") == "add_task") "topic:" + op.body.str("topicId") else op.body.str("conversationId")
        if (drafts[key] == op.body.str("text").ifEmpty { op.body.str("request") }) drafts.remove(key)
        error = data.str("notice")
    }

    override fun onCleared() {
        detach()
        settings.close()
        http.dispatcher.cancelAll()
        http.connectionPool.evictAll()
    }
}
