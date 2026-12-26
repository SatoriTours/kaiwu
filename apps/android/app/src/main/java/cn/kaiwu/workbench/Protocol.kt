package cn.kaiwu.workbench

import cn.kaiwu.shared.*
import kotlinx.serialization.json.*

internal fun JsonObject.str(key: String) = (this[key] as? JsonPrimitive)?.contentOrNull.orEmpty()
internal fun JsonObject.obj(key: String) = this[key] as? JsonObject ?: JsonObject(emptyMap())
internal fun JsonObject.rows(key: String) = (this[key] as? JsonArray).orEmpty().map { it.jsonObject }

// One decoder per socket. Partial or out-of-order frames never reach Compose.
internal class Stream {
    private var parts: StringBuilder? = null
    private var total = 0
    private var index = 0
    private var stream = ""
    private var agent = false
    private var raw = JsonObject(emptyMap())

    fun accept(frame: JsonObject): Board? {
        when (frame.str("type")) {
            "snapshot_start" -> {
                check(parts == null)
                total = frame.str("parts").toInt().also { require(it in 1..256) }
                parts = StringBuilder()
                index = 0
                return null
            }
            "snapshot_chunk" -> {
                check(index < total && frame.str("index").toInt() == index++)
                val data = frame.getValue("data").jsonPrimitive
                check(data.isString && data.content.length <= 256 * 1024)
                requireNotNull(parts).append(data.content)
                return null
            }
            "snapshot_end" -> {
                check(index == total)
                val full = Json.parseToJsonElement(requireNotNull(parts).toString()).jsonObject
                parts = null
                check(full.str("type") == "snapshot")
                return accept(full)
            }
            "snapshot" -> {
                check(parts == null)
                raw = frame.getValue("state").jsonObject
                stream = frame.str("streamId").also { require(it.isNotBlank()) }
                agent = frame.obj("capabilities").str("agent") == "true"
            }
            "patch" -> {
                check(parts == null && stream.isNotBlank() && frame.str("streamId") == stream)
                check(raw.str("revision") == frame.str("after"))
                val next = frame.rows("ops").fold(raw) { state, op ->
                    val path = op.getValue("path").jsonArray.map { it.jsonPrimitive.content }
                    require(path.size in 1..32)
                    state.patch(path, op).jsonObject
                }
                check(next.str("revision") == frame.str("revision"))
                raw = next
            }
            else -> error("未知同步帧")
        }
        return raw.board(agent)
    }
}

private fun JsonElement.patch(path: List<String>, op: JsonObject): JsonElement {
    val key = path.first()
    val kind = op.str("op")
    fun change(old: JsonElement?): JsonElement {
        if (path.size > 1) return requireNotNull(old).patch(path.drop(1), op)
        val value = op.getValue("value")
        return when (kind) {
            "add" -> { check(old == null); value }
            "replace" -> { check(old != null); value }
            "append" -> JsonPrimitive(requireNotNull(old).jsonPrimitive.content + value.jsonPrimitive.content)
            else -> error("未知同步操作")
        }
    }
    return when (this) {
        is JsonObject -> if (path.size == 1 && kind == "remove") {
            check(containsKey(key))
            JsonObject(this - key)
        } else JsonObject(this + (key to change(this[key])))
        is JsonArray -> {
            val i = key.toInt()
            require(i in 0..size)
            val next = change(getOrNull(i))
            JsonArray(toMutableList().apply { if (i == size) add(next) else this[i] = next })
        }
        else -> error("同步路径无效")
    }
}

private fun JsonObject.board(agent: Boolean): Board {
    val topics = rows("topics").groupBy { it.str("projectId") }
    val projects = obj("projects").values.map { p ->
        val id = p.jsonObject.str("id")
        Project(id, p.jsonObject.str("name"), topics[id].orEmpty().map { Topic(it.str("id"), it.str("name")) })
    }.sortedBy { it.name }
    val tasks = obj("tasks").values.mapNotNull { value ->
        val task = value.jsonObject
        if (task.str("archived") == "true") return@mapNotNull null
        val conv = obj("conversations").obj(task.str("conversationId"))
        val exec = obj("executions").obj(task.str("executionId"))
        task.toTask(conv, exec, agent)
    }
    return Board(projects, tasks, str("revision").toLong(), str("structureRevision").toLongOrNull() ?: 0)
}

private fun JsonObject.toTask(c: JsonObject, x: JsonObject, agent: Boolean): Task {
    val linked = str("conversationId") == c.str("id") && str("id") == c.str("taskId") &&
        str("projectId") == c.str("projectId")
    val busy = c.str("runState") in listOf("starting", "running")
    val rounds = c.rows("rounds")
    val last = rounds.lastOrNull { it.str("phase") != "answered" }
    val pending = c.rows("interactions").any { it.str("blocking") == "true" && it.str("status") == "pending" }
    val awaiting = pending || str("status") == "waiting_user" || x.str("phase") == "awaiting_user"
    val confirm = if (linked && !busy && !awaiting && str("status") == "needs_confirmation" &&
        c.str("runState") in listOf("idle", "interrupted", "failed") &&
        x.str("id") == str("executionId") && x.str("phase") == "awaiting_review") {
        when {
            last?.str("phase") == "finished" -> last.str("id").ifBlank { null }
            rounds.isEmpty() && x.str("finishedAt").isNotBlank() ->
                "legacy:" + x.str("id") + ":" + x.str("finishedAt")
            else -> null
        }
    } else null
    val status = when {
        awaiting -> "waiting_user"
        busy -> "running"
        confirm != null -> "needs_confirmation"
        str("status") == "completed" -> "completed"
        c.str("runState") == "failed" || x.str("phase") == "failed" -> "failed"
        str("status") == "needs_confirmation" || x.str("phase") == "interrupted" -> "interrupted"
        else -> str("status")
    }
    val hint = when {
        !linked -> "会话未同步"
        awaiting -> "请在 Web 工作台处理待答问题"
        busy -> "执行中，切换页面不会中断"
        !agent -> "服务器未检测到 pi"
        c.obj("profile").str("model").isBlank() -> "请先在 Web 工作台为此会话选择模型"
        else -> ""
    }
    val messages = if (!linked) emptyList() else c.rows("messages").mapNotNull {
        val text = it.str("displayText").ifBlank { it.str("text") }.substringBefore("<kaiwu-report>").trim()
        if (text.isBlank()) null else Message(it.str("role") == "user", text)
    }
    val progress = buildList {
        val report = last?.obj("report")
        if (report != null) {
            report.str("summary").takeIf { it.isNotBlank() }?.let { add("AI 摘要 · " + it) }
            for (key in listOf("plan", "results", "blockers", "next")) {
                (report[key] as? JsonArray)?.forEach { add("· " + it.jsonPrimitive.content) }
            }
            report.rows("checks").forEach { add("AI 验证说明 · " + it.str("title") + " " + it.str("claim")) }
        }
        val tools = last?.rows("tools") ?: x.rows("tools")
        tools.takeLast(8).forEach {
            val state = if (it.str("failed") == "true") "失败" else if (it.str("result").isBlank()) "已调用" else "已返回"
            add("工具 · " + it.str("name") + "  " + state)
        }
        c.str("error").ifBlank { x.str("error") }.takeIf { it.isNotEmpty() }?.let { add(it) }
    }
    return Task(str("id"), str("projectId"), str("topicId"), str("title"), str("request"),
        str("conversationId"), status, messages, progress, confirm,
        hint.isEmpty() && status in listOf("idle", "failed", "interrupted"), hint.isEmpty(), hint)
}
