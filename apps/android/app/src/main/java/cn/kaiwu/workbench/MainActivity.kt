package cn.kaiwu.workbench

import android.os.Bundle
import androidx.activity.ComponentActivity
import androidx.activity.compose.BackHandler
import androidx.activity.compose.setContent
import androidx.activity.enableEdgeToEdge
import androidx.compose.foundation.layout.*
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import androidx.lifecycle.ViewModelProvider
import cn.kaiwu.shared.*

class MainActivity : ComponentActivity() {
    private val connection by lazy { ViewModelProvider(this)[Connection::class.java] }
    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        enableEdgeToEdge()
        setContent { KaiwuTheme { Workspace(connection) } }
    }
    override fun onStart() { super.onStart(); connection.foreground(true) }
    override fun onStop() { connection.foreground(false); super.onStop() }
}

@Composable
private fun Workspace(app: Connection) {
    var projectId by rememberSaveable { mutableStateOf("") }
    var taskId by rememberSaveable { mutableStateOf("") }
    val board = app.board
    val project = board?.projects?.firstOrNull { it.id == projectId } ?: board?.projects?.firstOrNull()
    val task = board?.tasks?.firstOrNull { it.project == project?.id && it.id == taskId }
    val enabled = app.online && !app.busy && !app.unknown
    BackHandler(task != null) { taskId = "" }
    Column(Modifier.fillMaxSize().safeDrawingPadding().imePadding()) {
        Row(Modifier.fillMaxWidth().padding(horizontal = 12.dp), verticalAlignment = Alignment.CenterVertically) {
            if (task != null) TextButton({ taskId = "" }) { Text("‹ 看板") }
            else Text("开悟", Modifier.padding(start = 8.dp), fontWeight = FontWeight.Bold, style = MaterialTheme.typography.titleLarge)
            Spacer(Modifier.weight(1f))
            if (app.signedIn && !app.online) TextButton(app::connect) { Text("重新连接") }
            if (task == null) {
                UpdateButton()
                if (app.signedIn) TextButton({ taskId = ""; projectId = ""; app.logout() }) { Text("退出") }
            }
        }
        if (app.busy) LinearProgressIndicator(Modifier.fillMaxWidth())
        if (app.error.isNotBlank()) Text(app.error, Modifier.padding(horizontal = 20.dp, vertical = 8.dp),
            color = MaterialTheme.colorScheme.error, style = MaterialTheme.typography.bodyMedium)
        if (app.unknown) TextButton(app::lookup, enabled = !app.busy && app.online) { Text("查询操作回执") }
        when {
            !app.signedIn -> Login(app.address, { app.address = it }, app.busy) {
                taskId = ""; projectId = ""; app.login(it)
            }
            board == null -> Unit
            project == null -> Text("还没有项目，请先在 Web 工作台添加。", Modifier.padding(20.dp))
            task == null -> BoardView(board, project, { projectId = it.id }, { taskId = it.id }, enabled, app.drafts) { topic, request ->
                app.submit("add_task", project.id, topic = topic, text = request)
            }
            else -> key(task.id) {
                val draft = app.drafts[task.conversation].orEmpty()
                TaskView(task, enabled, draft, { app.drafts[task.conversation] = it }) { kind ->
                    app.submit(kind, project.id, task, text = draft)
                }
            }
        }
    }
}
