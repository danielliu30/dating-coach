from fastapi.testclient import TestClient

from app.main import app

client = TestClient(app)


def test_probe_endpoint_returns_typed_probes() -> None:
    resp = client.post(
        "/coach/probe",
        json={
            "draft": "how was work? did you see the game?",
            "thread": [
                {"position": 0, "sender": "match", "body": "hey"},
                {"position": 1, "sender": "self", "body": "hi"},
                {"position": 2, "sender": "self", "body": "you there?"},
            ],
        },
    )
    assert resp.status_code == 200
    body = resp.json()
    assert body["model_version"]
    kinds = [p["kind"] for p in body["probes"]]
    assert kinds[0] == "before-you-send"
    assert "pattern-probe" in kinds


def test_probe_endpoint_has_no_suggested_text_field() -> None:
    resp = client.post("/coach/probe", json={"draft": "want to grab drinks?"})
    for probe in resp.json()["probes"]:
        assert set(probe.keys()) <= {"kind", "text", "anchor_positions"}


def test_probe_endpoint_rejects_bad_requests() -> None:
    assert client.post("/coach/probe", json={"draft": ""}).status_code == 422
    assert client.post("/coach/probe", json={}).status_code == 422
    dup_thread = {
        "draft": "hi",
        "thread": [
            {"position": 0, "sender": "self", "body": "a"},
            {"position": 0, "sender": "match", "body": "b"},
        ],
    }
    assert client.post("/coach/probe", json=dup_thread).status_code == 422
