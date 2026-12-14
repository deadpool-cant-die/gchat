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
    assert {tool["name"] for tool in tools} == {"draft", "preview", "read", "spaces"}
    draft = call("draft", target="room", text="hello")["result"]["structuredContent"]
    preview = call("preview", id=draft["id"])["result"]["structuredContent"]
    assert preview == draft and preview["text"] == "hello"
    for name, args in [("send", {}), ("auth", {}), ("draft", {"target": "room", "text": "hello", "file": "unused"}), ("preview", {"id": "../token"})]:
        answer = call(name, **args)
        assert "error" in answer or answer["result"]["isError"]
    resources = send("resources/list", {})["result"]["resources"]
    resource = {"uri": resources[0]["uri"]}
    assert resource["uri"] == "gchat://events/spaces/A"
    assert "result" in send("resources/subscribe", resource)
    if os.getenv("GCHAT_TEST_PEER"):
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
