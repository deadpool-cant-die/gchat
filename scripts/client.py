"""Independent line-delimited MCP client for installed and fake-API tests."""
import json
import os
import signal
import subprocess
import sys

signal.alarm(20)
peer = subprocess.Popen(sys.argv[1:], stdin=subprocess.PIPE, stdout=subprocess.PIPE, text=True)
sequence = 0


def send(method, params, request=True):
    global sequence
    message = {"jsonrpc": "2.0", "method": method, "params": params}
    if request:
        sequence += 1
        message["id"] = sequence
    peer.stdin.write(json.dumps(message) + "\n")
    peer.stdin.flush()
    if request:
        answer = json.loads(peer.stdout.readline())
        assert answer["id"] == sequence
        return answer


def call(name, **arguments):
    return send("tools/call", {"name": name, "arguments": arguments})


try:
    init = send("initialize", {
        "protocolVersion": "2025-06-18",
        "capabilities": {},
        "clientInfo": {"name": "test", "version": "1"},
    })["result"]
    assert init["capabilities"]["resources"]["subscribe"]
    send("notifications/initialized", {}, False)
    tools = send("tools/list", {})["result"]["tools"]
    assert {tool["name"] for tool in tools} == {"cli", "draft", "preview", "read", "send", "spaces"}
    draft = call("draft", target="room", text="hello")["result"]["structuredContent"]
    preview = call("preview", id=draft["id"])["result"]["structuredContent"]
    assert preview == draft and preview["text"] == "hello"
    # A wrong hash must stop before any dialog opens.
    assert call("send", id=draft["id"], hash="0" * 64, room=draft["room"], space=draft["space"], target=draft["target"], text=draft["text"])["result"]["structuredContent"]["status"] == "not_sent"
    for name, args in [("cli", {"args": []}), ("cli", {"args": ["events", "room"]}), ("send", {}), ("auth", {}), ("draft", {"target": "room", "text": "hello", "file": "unused"}), ("preview", {"id": "../token"})]:
        answer = call(name, **args)
        assert "error" in answer or answer["result"]["isError"]
    if not os.getenv("GCHAT_TEST_PEER"):
        def cli(*args):
            return call("cli", args=args)["result"]["structuredContent"]

        listed = cli("target", "list")
        assert listed["exitCode"] == 0 and "spaces/A" in listed["stdout"]
        added = cli("draft", "room", "--text", "$(id) 'quoted'", "--no-footer")
        assert json.loads(cli("show", added["stdout"].strip())["stdout"])["text"] == "$(id) 'quoted'"
        assert "dry-run" in cli("send", added["stdout"].strip())["stdout"]
        assert cli("send", draft["id"], "--hash", "0" * 64, "--go")["exitCode"] == 1
        assert cli("no-such-command")["exitCode"] == 2
    resources = send("resources/list", {})["result"]["resources"]
    resource = {"uri": resources[0]["uri"]}
    assert resource["uri"] == "gchat://events/spaces/A"
    assert "result" in send("resources/subscribe", resource)
    if os.getenv("GCHAT_TEST_PEER"):
        sent = call("send", id=draft["id"], hash=draft["hash"], room=draft["room"], space=draft["space"], target=draft["target"], text=draft["text"])["result"]["structuredContent"]
        assert sent == {"status": "sent", "message": "spaces/A/messages/sent"}
        notification = json.loads(peer.stdout.readline())
        assert notification["method"] == "notifications/resources/updated"
        assert notification["params"]["uri"] == resource["uri"]
        text = send("resources/read", resource)["result"]["contents"][0]["text"]
        assert len(json.loads(text)["events"]) == 1 and "GETprivate" not in text
        items = call("read", target="room")["result"]["structuredContent"]["items"]
        assert len(items) == 1 and "GETprivate" not in items[0]["text"]
    assert "result" in send("resources/unsubscribe", resource)
finally:
    peer.stdin.close()
    assert peer.wait(timeout=5) == 0
