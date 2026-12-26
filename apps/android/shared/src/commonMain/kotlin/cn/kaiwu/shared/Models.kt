package cn.kaiwu.shared

data class Project(val id: String, val name: String, val topics: List<Topic>)
data class Topic(val id: String, val name: String)
data class Message(val own: Boolean, val text: String)
data class Task(
    val id: String, val project: String, val topic: String,
    val title: String, val request: String, val conversation: String,
    val status: String, val messages: List<Message>,
    val progress: List<String>, val confirmId: String?,
    val canStart: Boolean, val canSend: Boolean, val hint: String,
)
data class Board(val projects: List<Project>, val tasks: List<Task>, val revision: Long, val structure: Long)

fun statusName(status: String) = when (status) {
    "idle" -> "未开始"
    "running" -> "执行中"
    "waiting_user" -> "待你处理"
    "needs_confirmation" -> "待验收"
    "failed" -> "执行失败"
    "interrupted" -> "已中断"
    "completed" -> "已完成"
    else -> "待核查"
}
