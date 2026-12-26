package cn.kaiwu.shared

import androidx.compose.foundation.*
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.*
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.*
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.*
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp

@Composable
fun KaiwuTheme(content: @Composable () -> Unit) {
    val scheme = if (isSystemInDarkTheme()) darkColorScheme(
        primary = Color(0xff94dbc0), onPrimary = Color(0xff072e21),
        primaryContainer = Color(0xff21483c), onPrimaryContainer = Color(0xffcdf2e5),
        background = Color(0xff111a1c), surface = Color(0xff1e282b),
        surfaceVariant = Color(0xff29383a), onSurfaceVariant = Color(0xffbacac6)
    ) else lightColorScheme(
        primary = Color(0xff17664e), onPrimary = Color.White,
        primaryContainer = Color(0xffd9eee4), onPrimaryContainer = Color(0xff124635),
        background = Color(0xfff3f6f4), surface = Color.White, onSurface = Color(0xff182820),
        surfaceVariant = Color(0xffe8eeeb), onSurfaceVariant = Color(0xff475c53)
    )
    MaterialTheme(colorScheme = scheme) {
        Surface(Modifier.fillMaxSize(), color = scheme.background) { content() }
    }
}

@Composable
fun Login(address: String, setAddress: (String) -> Unit, busy: Boolean, login: (String) -> Unit) {
    var token by remember { mutableStateOf("") }
    Column(
        Modifier.fillMaxSize().verticalScroll(rememberScrollState()).padding(20.dp),
        verticalArrangement = Arrangement.Center, horizontalAlignment = Alignment.CenterHorizontally
    ) {
        Surface(Modifier.widthIn(max = 440.dp), shape = RoundedCornerShape(22.dp)) {
            Column(Modifier.padding(24.dp), verticalArrangement = Arrangement.spacedBy(14.dp)) {
                Text("连接工作台", style = MaterialTheme.typography.headlineSmall, fontWeight = FontWeight.Bold)
                Text("仅在可信局域网或 VPN 内使用，HTTP 连接未加密。", style = MaterialTheme.typography.bodySmall)
                OutlinedTextField(address, setAddress, Modifier.fillMaxWidth(), enabled = !busy,
                    label = { Text("服务器地址") }, placeholder = { Text("http://192.168.x.x:7331") },
                    keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Uri), singleLine = true)
                OutlinedTextField(token, { token = it }, Modifier.fillMaxWidth(), enabled = !busy,
                    label = { Text("访问令牌") }, keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Password),
                    visualTransformation = PasswordVisualTransformation(), singleLine = true)
                Button({ login(token.trim()); token = "" }, Modifier.fillMaxWidth().height(48.dp),
                    enabled = !busy && address.isNotBlank() && token.isNotBlank()) {
                    Text(if (busy) "连接中…" else "进入工作台")
                }
            }
        }
    }
}

@Composable
private fun Status(task: Task) {
    val colors = MaterialTheme.colorScheme
    val alert = task.status == "failed"
    Surface(color = if (alert) colors.errorContainer else colors.primaryContainer,
        contentColor = if (alert) colors.onErrorContainer else colors.onPrimaryContainer,
        shape = RoundedCornerShape(8.dp)) {
        Text(statusName(task.status), Modifier.padding(horizontal = 8.dp, vertical = 4.dp),
            style = MaterialTheme.typography.labelMedium)
    }
}

@Composable
fun BoardView(board: Board, project: Project, choose: (Project) -> Unit, open: (Task) -> Unit,
              enabled: Boolean, drafts: MutableMap<String, String>, create: (String, String) -> Unit) {
    var menu by remember { mutableStateOf(false) }
    var topicId by remember(project.id) { mutableStateOf<String?>(null) }
    val topic = project.topics.firstOrNull { it.id == topicId } ?: project.topics.firstOrNull()
    val tasks = board.tasks.filter { it.project == project.id }
    var createDialog by remember(project.id, topic?.id) { mutableStateOf(false) }
    Column(Modifier.fillMaxSize().padding(horizontal = 16.dp)) {
        Row(Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) {
            Box(Modifier.weight(1f)) {
                TextButton({ menu = true }) {
                    Text(project.name + "  ▾", style = MaterialTheme.typography.titleLarge,
                        maxLines = 1, overflow = TextOverflow.Ellipsis, fontWeight = FontWeight.Bold)
                }
                DropdownMenu(menu, { menu = false }) {
                    board.projects.forEach { p ->
                        DropdownMenuItem({ Text(p.name) }, { choose(p); menu = false })
                    }
                }
            }
            Button({ createDialog = true }, enabled = enabled && topic != null) { Text("＋ 新任务") }
        }
        LazyRow(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
            items(project.topics, key = { it.id }) { t ->
                FilterChip(topic?.id == t.id, { topicId = t.id }, {
                    Text(t.name + "  " + tasks.count { it.topic == t.id })
                })
            }
        }
        val visible = tasks.filter { it.topic == topic?.id }
        key(project.id, topic?.id) {
            LazyColumn(verticalArrangement = Arrangement.spacedBy(10.dp),
                contentPadding = PaddingValues(vertical = 12.dp)) {
                if (visible.isEmpty()) item { Text("专题下还没有任务，点击「新任务」记录需求。", Modifier.padding(12.dp)) }
                items(visible, key = { it.id }) { task ->
                    Surface({ open(task) }, Modifier.fillMaxWidth(), shape = RoundedCornerShape(16.dp)) {
                        Column(Modifier.padding(16.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                            Row(verticalAlignment = Alignment.Top, horizontalArrangement = Arrangement.spacedBy(12.dp)) {
                                Text(task.title, Modifier.weight(1f), maxLines = 3, overflow = TextOverflow.Ellipsis,
                                    style = MaterialTheme.typography.titleMedium, fontWeight = FontWeight.SemiBold)
                                Status(task)
                            }
                            val preview = task.messages.lastOrNull()?.text ?: task.request
                            if (preview != task.title) Text(preview, maxLines = 2, overflow = TextOverflow.Ellipsis,
                                color = MaterialTheme.colorScheme.onSurfaceVariant, style = MaterialTheme.typography.bodyMedium)
                        }
                    }
                }
            }
        }
    }
    if (createDialog && topic != null) {
        val k = "topic:" + topic.id
        val request = drafts[k].orEmpty()
        AlertDialog({ createDialog = false }, title = { Text("新任务 · " + topic.name) }, text = {
            OutlinedTextField(request, { drafts[k] = it }, label = { Text("想实现什么？") }, minLines = 3, maxLines = 7)
        }, confirmButton = {
            TextButton({ create(topic.id, request); createDialog = false }, enabled = enabled && request.isNotBlank() && request.length <= 5000) { Text("创建") }
        }, dismissButton = { TextButton({ createDialog = false }) { Text("取消") } })
    }
}

@Composable
fun TaskView(task: Task, enabled: Boolean, draft: String, edit: (String) -> Unit, command: (String) -> Unit) {
    var reviewing by remember(task.id, task.confirmId) { mutableStateOf(false) }
    var expanded by remember(task.id) { mutableStateOf(false) }
    Column(Modifier.fillMaxSize().padding(horizontal = 16.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
        Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(10.dp)) {
            Text(task.title, Modifier.weight(1f), maxLines = 2, overflow = TextOverflow.Ellipsis,
                style = MaterialTheme.typography.titleMedium, fontWeight = FontWeight.Bold)
            Status(task)
        }
        val list = rememberLazyListState()
        LaunchedEffect(task.messages.size) {
            if (task.messages.isNotEmpty()) list.scrollToItem(task.messages.size)
        }
        LazyColumn(Modifier.weight(1f), state = list, verticalArrangement = Arrangement.spacedBy(10.dp)) {
            item {
                Column(Modifier.padding(vertical = 6.dp)) {
                    Text("任务要求", style = MaterialTheme.typography.labelLarge, color = MaterialTheme.colorScheme.primary)
                    Text(task.request)
                }
            }
            items(task.messages) { msg ->
                Box(Modifier.fillMaxWidth(), contentAlignment = if (msg.own) Alignment.CenterEnd else Alignment.CenterStart) {
                    Surface(Modifier.fillMaxWidth(if (msg.own) .86f else .95f), shape = RoundedCornerShape(14.dp),
                        color = if (msg.own) MaterialTheme.colorScheme.primaryContainer else MaterialTheme.colorScheme.surface) {
                        Text(msg.text, Modifier.padding(14.dp), style = MaterialTheme.typography.bodyMedium)
                    }
                }
            }
            if (task.progress.isNotEmpty()) item {
                Surface({ expanded = !expanded }, Modifier.fillMaxWidth(), shape = RoundedCornerShape(12.dp)) {
                    Column(Modifier.padding(14.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) {
                        Text(if (expanded) "收起进展  ▴" else "查看进展  ▾", color = MaterialTheme.colorScheme.primary)
                        (if (expanded) task.progress else task.progress.takeLast(1)).forEach {
                            Text(it, style = MaterialTheme.typography.bodySmall)
                        }
                    }
                }
            }
        }
        if (task.hint.isNotBlank()) Text(task.hint, style = MaterialTheme.typography.bodySmall)
        if (task.confirmId != null) Button({ reviewing = true }, Modifier.fillMaxWidth(), enabled) { Text("确认结果") }
        if (task.canStart) OutlinedButton({ command("start_task") }, Modifier.fillMaxWidth(), enabled) {
            Text(if (task.status == "idle") "开始开发" else "继续开发")
        }
        Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(6.dp)) {
            OutlinedTextField(draft, edit, Modifier.weight(1f), placeholder = { Text("给任务发消息") }, maxLines = 4)
            Button({ command("send_message") }, enabled = enabled && task.canSend && draft.isNotBlank()) { Text("发送") }
        }
        Spacer(Modifier.height(2.dp))
    }
    if (reviewing && task.confirmId != null) AlertDialog({ reviewing = false },
        title = { Text("确认完成这项任务？") }, text = { Text("只确认当前开发结果。代码合并与推送需要另外审核。") },
        confirmButton = { TextButton({ reviewing = false; command("confirm_result") }, enabled = enabled) { Text("确认完成") } },
        dismissButton = { TextButton({ reviewing = false }) { Text("再看看") } })
}
