package cn.kaiwu.workbench

import kotlinx.serialization.json.*
import org.junit.Assert.*
import org.junit.Test

class ProtocolTest {
    private val snapshot = """{
      "type":"snapshot","streamId":"s","capabilities":{"agent":true},
      "state":{"revision":1,"structureRevision":1,
      "projects":{"p":{"id":"p","name":"项目"}},
      "topics":[{"id":"topic","name":"专题","projectId":"p"}],
      "tasks":{"t":{"id":"t","projectId":"p","topicId":"topic","title":"测试","conversationId":"c","executionId":"e","status":"needs_confirmation"},
      "old":{"id":"old","archived":true}},
      "executions":{"e":{"id":"e","phase":"awaiting_review","finishedAt":"time"}},
      "conversations":{"c":{"id":"c","taskId":"t","projectId":"p","profile":{"model":"test"},"runState":"idle",
      "messages":[{"text":"前缀","role":"assistant"}],"rounds":[{"id":"r","phase":"finished"},{"id":"q","phase":"answered"}]}}}}
    """.trimIndent()
    private fun parse(input: String) = Json.parseToJsonElement(input).jsonObject
    private fun task(input: String) = Stream().accept(parse(input))!!.tasks.single()

    @Test fun restoresOnlyAfterCompleteSnapshotAndAppliesPatch() {
        val stream = Stream()
        assertNull(stream.accept(parse("""{"type":"snapshot_start","parts":2}""")))
        listOf(snapshot.take(6), snapshot.drop(6)).forEachIndexed { i, s ->
            assertNull(stream.accept(buildJsonObject { put("type", "snapshot_chunk"); put("index", i); put("data", s) }))
        }
        val board = stream.accept(parse("""{"type":"snapshot_end"}"""))!!
        assertEquals("专题", board.projects.single().topics.single().name)
        assertEquals("r", board.tasks.single().confirmId)
        val patch = parse("""{"type":"patch","streamId":"s","after":1,"revision":2,"ops":[
          {"op":"append","path":["conversations","c","messages","0","text"],"value":"后缀"},
          {"op":"add","path":["conversations","c","rounds","2"],"value":{"id":"next","phase":"interrupted"}},
          {"op":"remove","path":["tasks","old"]},
          {"op":"replace","path":["revision"],"value":2}]}""")
        val updated = stream.accept(patch)!!.tasks.single()
        assertEquals("前缀后缀", updated.messages.single().text)
        assertNull(updated.confirmId)
        assertEquals("前缀", board.tasks.single().messages.single().text)
        assertThrows(IllegalStateException::class.java) { stream.accept(patch) }
    }

    @Test fun rejectsUnorderedChunksAndOtherStreams() {
        val stream = Stream()
        stream.accept(parse("""{"type":"snapshot_start","parts":2}"""))
        assertThrows(IllegalStateException::class.java) {
            stream.accept(parse("""{"type":"snapshot_chunk","index":1,"data":"x"}"""))
        }
        val another = Stream()
        another.accept(parse(snapshot))
        assertThrows(IllegalStateException::class.java) {
            another.accept(parse("""{"type":"patch","streamId":"other","after":1,"revision":2}"""))
        }
    }

    @Test fun onlyCompletedMatchingDevelopmentRoundCanBeConfirmed() {
        assertEquals("r", task(snapshot).confirmId)
        assertNull(task(snapshot.replace("awaiting_review", "interrupted")).confirmId)
        assertNull(task(snapshot.replace("idle", "running")).confirmId)
        assertNull(task(snapshot.replace("answered", "failed")).confirmId)
        assertNull(task(snapshot.replace("needs_confirmation", "waiting_user")).confirmId)
        assertNull(task(snapshot.replace("\"taskId\":\"t\"", "\"taskId\":\"other\"")).confirmId)
        assertEquals("legacy:e:time", task(snapshot.replace("""[{"id":"r","phase":"finished"},{"id":"q","phase":"answered"}]""", "[]")).confirmId)
    }

    @Test fun receiptLookupDoesNotRepeatCommands() {
        val op = Pending("op", parse("""{"type":"start_task","taskId":"t"}"""))
        assertEquals("commands", parse(op.frame()).str("method"))
        val lookup = parse(op.frame(lookup = true))
        assertEquals("operations/op", lookup.str("method"))
        assertFalse(lookup.containsKey("body"))
    }

    @Test fun loginOnlyAcceptsExplicitPrivateServers() {
        assertEquals("http://192.168.2.91:7331", origin("http://192.168.2.91:7331/"))
        assertEquals("http://localhost:7331", origin("http://localhost:7331"))
        for (url in listOf("http://8.8.8.8:7331", "http://192.168.1.2:7331/path",
            "http://u:p@localhost:7331", "http://10.2.1.1:7331?x=1", "https://localhost:7331")) {
            assertThrows(IllegalArgumentException::class.java) { origin(url) }
        }
    }

    @Test fun updatesRequireChannelDigestAndNewerBuild() {
        val dev = """{"tag_name":"dev","draft":false,"prerelease":true,"body":"versionCode=3",
        "assets":[{"name":"kaiwu-dev.apk","digest":"sha256:${"a".repeat(64)}"}]}"""
        assertEquals(3, release(parse(dev), true, 2)!!.code)
        assertNull(release(parse(dev), true, 3))
        assertThrows(IllegalArgumentException::class.java) { release(parse(dev), false, 1) }
        assertThrows(IllegalArgumentException::class.java) { release(parse(dev.replace("sha256:", "")), true, 1) }
        val stable = dev.replace("kaiwu-dev", "kaiwu").replace("dev", "v1.2.3").replace("true", "false")
        assertEquals("kaiwu.apk", release(parse(stable), false, 1)!!.apk)
    }
}
