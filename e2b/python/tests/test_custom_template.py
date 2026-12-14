"""Custom protocol tests with real E2B config/HTTP construction, no live cluster."""

import inspect
import json
import os

import httpx
import pytest
from e2b import ConnectionConfig
from e2b_code_interpreter import Sandbox as E2BSandbox

k8s = pytest.importorskip("kubernetes.client")

from openkruise_agents import (
    Sandbox,
    Template,
    TemplateAPIError,
    TemplateProtocolError,
    TemplateStateError,
    TemplateWaitTimeout,
    patch_e2b,
)
from openkruise_agents import template as module
from openkruise_agents.models import (
    UNSET,
    BusinessProcessOptions,
    CheckpointStrategy,
    Container,
    PauseStrategy,
    PodSpec,
    RuntimeConfig,
    RunCommand,
    SandboxTemplateSpec,
    TemplateBuildOptions,
    VolumeClaimTemplate,
)


def minimal_spec() -> SandboxTemplateSpec:
    return SandboxTemplateSpec(containers=[Container(name="main", image="python:3.12")])


def summary(status="Pending", name="demo", **extra):
    return {"name": name, "templateId": name, "status": status, **extra}


@pytest.fixture
def mock_transport(monkeypatch):
    monkeypatch.setenv(
        "E2B_API_URL", "https://example.test:8443/kruise/api?old=1#fragment"
    )
    monkeypatch.setenv("E2B_DOMAIN", "example.test")
    monkeypatch.setenv("E2B_API_KEY", "team-key")
    monkeypatch.setenv("E2B_VALIDATE_API_KEY", "false")
    monkeypatch.setenv("E2B_DEBUG", "false")
    requests = []
    responder = [lambda _request: httpx.Response(200, json=summary("Ready"))]

    def handle(request):
        requests.append(request)
        return responder[0](request)

    transport = httpx.MockTransport(handle)
    from e2b.api import client_sync

    monkeypatch.setattr(client_sync, "get_transport", lambda _config, **kw: transport)
    return requests, responder


@pytest.mark.parametrize(
    "url,expected",
    [
        ("http://example.test/kruise/api", "http://example.test:8081"),
        ("https://example.test:443/other/path?x=1#f", "https://example.test:8081"),
        ("http://[::1]:8080/kruise/api", "http://[::1]:8081"),
        ("https://[2001:db8::1]/x", "https://[2001:db8::1]:8081"),
    ],
)
def test_origin_uses_final_e2b_url(url, expected):
    assert module._origin(url) == expected


@pytest.mark.parametrize(
    "url",
    [
        "example.test/path",
        "ftp://example.test",
        "https://user:secret@example.test",
        "http://example.test:bad",
    ],
)
def test_invalid_origin_fails_without_fallback(url):
    with pytest.raises(ValueError):
        module._origin(url)


def test_full_workflow_and_legacy_consumption(mock_transport, monkeypatch):
    requests, responder = mock_transport
    patch_e2b(https=False, validate_key=False)
    original_url = os.environ["E2B_API_URL"]
    observed = ["Pending", "Ready"]

    def serve(request):
        if request.url.port == 8081:
            assert request.headers["X-API-KEY"] == "team-key"
            if request.method == "POST":
                assert (
                    json.loads(request.content)["spec"]["containers"][0]["image"]
                    == "python:3.12"
                )
                return httpx.Response(201, json=summary())
            if request.method == "DELETE":
                return httpx.Response(204)
            if request.url.path == "/v1/templates":
                return httpx.Response(
                    200, json=[summary("Ready"), summary("Building", name="other")]
                )
            assert request.url.path == "/v1/templates/demo"
            return httpx.Response(
                200, json=summary(observed.pop(0) if observed else "Ready")
            )
        # Real existing E2B Sandbox.create/kill; no custom consumption route.
        if request.method == "POST":
            assert request.url.path in (
                "/kruise/api/sandboxes",
                "/kruise/api/v2/sandboxes",
            )
            assert json.loads(request.content)["templateID"] == "demo"
            return httpx.Response(
                201,
                json={
                    "templateID": "demo",
                    "sandboxID": "sbx-1",
                    "clientID": "client",
                    "envdVersion": "0.2.0",
                    "domain": "example.test",
                },
            )
        assert request.method == "DELETE"
        assert request.url.path == "/kruise/api/sandboxes/sbx-1"
        return httpx.Response(204)

    responder[0] = serve
    built = Template.build(
        name="demo",
        spec=minimal_spec(),
    )
    assert built.id == "demo" and built.status == "Pending"
    assert built.wait_until_ready(timeout=1, interval=0.001) is built
    assert Template.get("demo").id == "demo"
    assert len(Template.list()) == 2
    sandbox = Sandbox.create(template=built.id)
    assert sandbox.sandbox_id == "sbx-1"
    sandbox.kill()
    Template.delete("demo")
    assert os.environ["E2B_API_URL"] == original_url
    assert Sandbox is E2BSandbox
    assert requests[0].url.path == "/v1/templates"


@pytest.mark.skipif(
    "api_headers" not in inspect.signature(ConnectionConfig).parameters,
    reason="api_headers is not an existing option in this E2B version",
)
def test_auth_headers_transport_and_environment_preserved(mock_transport):
    requests, _ = mock_transport
    original = os.environ["E2B_API_URL"]
    Template.get(
        "demo",
        api_headers={"Authorization": "Bearer custom", "User-Agent": "test-agent"},
        access_token="fallback",
    )
    assert requests[0].headers["Authorization"] == "Bearer custom"
    assert requests[0].headers["User-Agent"] == "test-agent"
    assert requests[0].url.port == 8081
    assert requests[0].url.query == b""
    assert requests[0].url.fragment == ""
    assert os.environ["E2B_API_URL"] == original


@pytest.mark.parametrize(
    "options,expected",
    [
        ({}, "Bearer legacy"),
        ({"headers": {"authorization": "Bearer explicit"}}, "Bearer explicit"),
        (
            {
                "headers": {"Authorization": "Bearer default"},
                "api_headers": {"authorization": "Bearer custom"},
            },
            "Bearer custom",
        ),
    ],
)
def test_access_token_fallback_keeps_team_key(mock_transport, options, expected):
    requests, _ = mock_transport
    Template.get("demo", access_token="legacy", **options)
    assert requests[0].headers.get_list("authorization") == [expected]
    assert requests[0].headers["X-API-KEY"] == "team-key"


def test_build_options_wire_shape():
    assert TemplateBuildOptions().to_dict() == {}
    assert TemplateBuildOptions(checkpoint=None).to_dict() == {"checkpoint": None}
    assert TemplateBuildOptions(image_cache=False).to_dict() == {"imageCache": False}
    assert TemplateBuildOptions(
        checkpoint=True,
        business_process=BusinessProcessOptions(),
        run_commands=[RunCommand("pip install requests"), RunCommand(["a", "b"], user="root")],
    ).to_dict() == {
        "checkpoint": True,
        "businessProcess": {"startPolicy": "after_claim_initialization"},
        "runCommands": [
            {"command": "pip install requests"},
            {"command": ["a", "b"], "user": "root"},
        ],
    }


def test_full_podspec_pvc_and_sandbox_policy_are_flattened():
    spec = SandboxTemplateSpec(
        pod_spec=PodSpec(
            containers=[
                Container(
                    name="main",
                    image="python:3.12",
                    command=["sleep", "3600"],
                    env=[k8s.V1EnvVar(name="MODE", value="test")],
                    resources=k8s.V1ResourceRequirements(limits={"cpu": "1"}),
                    volume_mounts=[k8s.V1VolumeMount(name="data", mount_path="/data")],
                )
            ],
            init_containers=[Container(name="init", image="busybox:1.36")],
            node_selector={"role": "worker"},
            security_context=k8s.V1PodSecurityContext(run_as_user=1000),
            volumes=[
                k8s.V1Volume(
                    name="data",
                    persistent_volume_claim=k8s.V1PersistentVolumeClaimVolumeSource(
                        claim_name="data"
                    ),
                )
            ],
        ),
        volume_claim_templates=[
            VolumeClaimTemplate(
                "data",
                k8s.V1PersistentVolumeClaimSpec(
                    access_modes=["ReadWriteOnce"],
                    resources=k8s.V1VolumeResourceRequirements(
                        requests={"storage": "1Gi"}
                    ),
                ),
            )
        ],
        persistent_contents=["filesystem"],
        checkpoint=CheckpointStrategy(
            enable=True, storage_location="acr://registry.example/microsandbox/repo"
        ),
        runtimes=[RuntimeConfig("agent-runtime")],
        pause_strategy=PauseStrategy(type="Stop"),
    ).to_dict()
    assert "podSpec" not in spec and "template" not in spec
    assert spec["nodeSelector"] == {"role": "worker"}
    assert spec["containers"][0]["resources"]["limits"] == {"cpu": "1"}
    assert spec["volumeClaimTemplates"][0]["metadata"] == {"name": "data"}
    assert spec["checkpoint"] == {
        "enable": True,
        "storageLocation": "acr://registry.example/microsandbox/repo",
    }
    assert spec["persistentContents"] == ["filesystem"]
    assert spec["runtimes"] == [{"name": "agent-runtime"}]
    assert spec["pauseStrategy"] == {"type": "Stop"}
    with pytest.raises(ValueError):
        SandboxTemplateSpec(pod_spec=PodSpec(containers=[]), containers=[])


@pytest.mark.parametrize(
    "checkpoint,expected",
    [
        (UNSET, "omitted"),
        (CheckpointStrategy(), {}),
        (CheckpointStrategy(enable=False), {"enable": False}),
        (
            CheckpointStrategy(storage_location="acr://r/repo"),
            {"storageLocation": "acr://r/repo"},
        ),
        (
            CheckpointStrategy(enable=True, storage_location="acr://r/repo"),
            {"enable": True, "storageLocation": "acr://r/repo"},
        ),
    ],
)
def test_spec_checkpoint_wire_shape(mock_transport, checkpoint, expected):
    requests, responder = mock_transport
    responder[0] = lambda _request: httpx.Response(201, json=summary())
    spec = SandboxTemplateSpec(
        containers=[Container(name="main", image="python@sha256:abc")],
        checkpoint=checkpoint,
    )
    assert ("checkpoint" in spec.to_dict()) == (expected != "omitted")
    Template.build(name="demo", spec=spec)
    body = json.loads(requests[0].content)
    assert "options" not in body
    if expected == "omitted":
        assert "checkpoint" not in body["spec"]
    else:
        assert body["spec"]["checkpoint"] == expected


@pytest.mark.parametrize(
    "options,expected",
    [
        (UNSET, "omitted"),
        (None, None),
        (TemplateBuildOptions(), {}),
        (
            TemplateBuildOptions(checkpoint=True),
            {"checkpoint": True},
        ),
    ],
)
def test_build_serialization_presence(mock_transport, options, expected):
    requests, responder = mock_transport
    responder[0] = lambda _request: httpx.Response(201, json=summary())
    Template.build(
        name="demo",
        spec=minimal_spec(),
        options=options,
    )
    body = json.loads(requests[0].content)
    if expected == "omitted":
        assert "options" not in body
    else:
        assert body["options"] == expected


@pytest.mark.parametrize("status", ["Failed", "Deleting"])
def test_wait_terminal_state(mock_transport, status):
    _, responder = mock_transport
    responder[0] = lambda _request: httpx.Response(
        200, json=summary(status, message="definition invalid")
    )
    handle = Template(name="demo", template_id="demo", status="Pending")
    with pytest.raises(TemplateStateError) as error:
        handle.wait_until_ready(timeout=1)
    assert error.value.status == status


@pytest.mark.parametrize("status", [401, 403, 404, 400, 409])
def test_wait_terminal_http_error(mock_transport, status):
    requests, responder = mock_transport
    responder[0] = lambda _request: httpx.Response(
        status, json={"code": status, "message": "terminal", "request_id": "r1"}
    )
    with pytest.raises(TemplateAPIError) as error:
        Template(name="demo", template_id="demo", status="Pending").wait_until_ready(
            timeout=1
        )
    assert len(requests) == 1
    assert error.value.request_id == "r1"


def test_wait_retries_transient_and_polls_by_name(mock_transport):
    requests, responder = mock_transport
    attempts = [
        httpx.ConnectError("offline"),
        httpx.Response(503, json={"message": "retry"}),
        httpx.Response(200, json=summary("Ready")),
    ]

    def serve(_request):
        value = attempts.pop(0)
        if isinstance(value, Exception):
            raise value
        return value

    responder[0] = serve
    handle = Template(name="demo", template_id="demo", status="Pending")
    assert handle.wait_until_ready(timeout=1, interval=0.001) is handle
    assert all(request.url.path == "/v1/templates/demo" for request in requests)
    assert all(request.method == "GET" for request in requests)


def test_wait_rejects_mismatched_template_id(mock_transport):
    requests, responder = mock_transport
    responder[0] = lambda _request: httpx.Response(200, json=summary("Ready", "other"))
    with pytest.raises(TemplateProtocolError):
        Template(name="demo", template_id="demo", status="Pending").wait_until_ready(
            timeout=1
        )
    assert len(requests) == 1


def test_wait_total_budget_caps_request_and_sleep(mock_transport, monkeypatch):
    requests, responder = mock_transport
    clock = [0.0]
    monkeypatch.setattr(module.time, "monotonic", lambda: clock[0])
    monkeypatch.setattr(
        module.time, "sleep", lambda delay: clock.__setitem__(0, clock[0] + delay)
    )
    responder[0] = lambda _request: httpx.Response(503)
    with pytest.raises(TemplateWaitTimeout):
        Template(name="demo", template_id="demo", status="Pending").wait_until_ready(
            timeout=3, interval=2
        )
    assert clock[0] == 3
    assert len(requests) == 2
    assert requests[0].extensions["timeout"]["read"] == 3
    assert requests[1].extensions["timeout"]["read"] == 1
    assert all(request.method == "GET" for request in requests)


@pytest.mark.parametrize(
    "payload",
    [
        {},
        {"name": "demo", "status": "Ready"},
        summary("invalid"),
        {"name": "demo", "templateId": "other", "status": "Ready"},
        {"name": "demo", "templateId": None, "status": "Ready"},
    ],
)
def test_invalid_success_response(mock_transport, payload):
    _, responder = mock_transport
    responder[0] = lambda _request: httpx.Response(200, json=payload)
    with pytest.raises(TemplateProtocolError):
        Template.get("demo")


def test_failed_is_data_for_get_not_http_failure(mock_transport):
    _, responder = mock_transport
    responder[0] = lambda _request: httpx.Response(
        200, json=summary("Failed", message="invalid")
    )
    assert Template.get("demo").status == "Failed"


def test_delete_does_not_retry_503_or_lost_reply(mock_transport):
    requests, responder = mock_transport
    responder[0] = lambda _request: httpx.Response(
        503, json={"message": "cleanup continues"}
    )
    with pytest.raises(TemplateAPIError):
        Template.delete("demo")
    assert len(requests) == 1
    responder[0] = lambda _request: (_ for _ in ()).throw(
        httpx.ReadTimeout("lost response")
    )
    with pytest.raises(httpx.ReadTimeout):
        Template.delete("demo")
    assert len(requests) == 2


def test_no_public_url_client_or_namespace_options(mock_transport):
    requests, _ = mock_transport
    for option in ["api_url", "url", "port", "client", "namespace", "domain"]:
        with pytest.raises(TypeError):
            Template.get("demo", **{option: "forbidden"})
    assert not requests


def test_wait_keeps_handle_connection_snapshot(mock_transport, monkeypatch):
    requests, responder = mock_transport
    responder[0] = lambda _request: httpx.Response(201, json=summary())
    handle = Template.build(
        name="demo",
        spec=minimal_spec(),
    )
    monkeypatch.setenv("E2B_API_URL", "http://unrelated.test/kruise/api")
    monkeypatch.setenv("E2B_API_KEY", "different-team")
    responder[0] = lambda _request: httpx.Response(200, json=summary("Ready"))
    handle.wait_until_ready(timeout=1, interval=0.001)
    assert requests[-1].url.host == "example.test"
    assert requests[-1].url.scheme == "https"
    assert requests[-1].headers["X-API-KEY"] == "team-key"


def test_late_ready_does_not_escape_wait_budget(mock_transport, monkeypatch):
    _, responder = mock_transport
    clock = [0.0]
    monkeypatch.setattr(module.time, "monotonic", lambda: clock[0])

    def serve(_request):
        clock[0] = 2
        return httpx.Response(200, json=summary("Ready"))

    responder[0] = serve
    with pytest.raises(TemplateWaitTimeout):
        Template(name="demo", template_id="demo", status="Pending").wait_until_ready(
            timeout=1
        )


def test_post_failure_is_not_retried_or_rolled_back(mock_transport):
    requests, responder = mock_transport
    responder[0] = lambda _request: httpx.Response(
        503, json={"message": "partial creation"}
    )
    with pytest.raises(TemplateAPIError):
        Template.build(
            name="demo",
            spec=minimal_spec(),
        )
    assert len(requests) == 1 and requests[0].method == "POST"


@pytest.mark.parametrize("status", ["Pending", "Building", "Ready"])
def test_build_accepts_creation_status(mock_transport, status):
    _, responder = mock_transport
    responder[0] = lambda _request: httpx.Response(201, json=summary(status))
    assert Template.build(name="demo", spec=minimal_spec()).status == status


@pytest.mark.parametrize("status", ["Failed", "Deleting", "Unknown"])
def test_build_rejects_unexpected_creation_status(mock_transport, status):
    _, responder = mock_transport
    responder[0] = lambda _request: httpx.Response(201, json=summary(status))
    with pytest.raises(TemplateProtocolError):
        Template.build(name="demo", spec=minimal_spec())


def test_substrate_build_without_golden_snapshot(mock_transport):
    requests, responder = mock_transport
    responder[0] = lambda _request: httpx.Response(201, json=summary("Ready"))
    annotations = {"worker-selector": "pool=qa", "envd-inject-container": "main"}
    spec = SandboxTemplateSpec(
        containers=[
            Container(
                name="main",
                image="registry.example.com/app@sha256:" + "a" * 64,
                resources=k8s.V1ResourceRequirements(
                    limits={"cpu": "1", "memory": "2Gi"}
                ),
            )
        ],
        checkpoint=CheckpointStrategy(enable=False),
    )
    template = Template.build(
        name="demo", spec=spec, metadata={"annotations": annotations}
    )
    assert template.status == "Ready"
    assert len(requests) == 1
    body = json.loads(requests[0].content)
    assert body["metadata"] == {"annotations": annotations}
    assert body["spec"]["checkpoint"] == {"enable": False}
    assert "backend" not in body and "backend" not in body["spec"]


def test_backend_selector_is_not_a_template_option(mock_transport):
    requests, _ = mock_transport
    with pytest.raises(TypeError, match="backend"):
        Template.build(name="demo", spec=minimal_spec(), backend="substrate")
    assert not requests


@pytest.mark.parametrize("name", ["demo.v2", "a" * 64, "a." * 126 + "b"])
def test_dns_subdomain_lifecycle(mock_transport, name):
    requests, responder = mock_transport
    item = summary("Ready", name=name)

    def serve(request):
        if request.method == "POST":
            assert json.loads(request.content)["name"] == name
            return httpx.Response(201, json=summary("Building", name=name))
        if request.url.path == "/v1/templates":
            return httpx.Response(200, json=[summary(), item])
        assert request.url.path == "/v1/templates/" + name
        if request.method == "DELETE":
            return httpx.Response(204)
        return httpx.Response(200, json=item)

    responder[0] = serve
    assert Template.build(name=name, spec=minimal_spec()).id == name
    assert Template.get(name).name == name
    assert [t.name for t in Template.list()] == ["demo", name]
    Template.delete(name)
    assert [r.method for r in requests] == ["POST", "GET", "GET", "DELETE"]


@pytest.mark.parametrize(
    "name", ["", ".a", "a.", "a..b", "a.-b", "a-.b", "A", "a_b", "a/b", "a" * 254]
)
def test_invalid_subdomain_rejected_on_input_and_output(mock_transport, name):
    requests, responder = mock_transport
    with pytest.raises(ValueError):
        Template.get(name)
    assert not requests
    responder[0] = lambda _request: httpx.Response(200, json=[summary(name=name)])
    with pytest.raises(TemplateProtocolError):
        Template.list()


@pytest.mark.parametrize(
    "response",
    [
        httpx.Response(204),
        httpx.Response(200, text="not-json"),
        httpx.Response(200, json={}),
    ],
)
def test_invalid_list_success(mock_transport, response):
    _, responder = mock_transport
    responder[0] = lambda _request: response
    with pytest.raises(TemplateProtocolError):
        Template.list()


def test_delete_requires_empty_204(mock_transport):
    _, responder = mock_transport
    responder[0] = lambda _request: httpx.Response(200, json={})
    with pytest.raises(TemplateProtocolError):
        Template.delete("demo")


def test_wait_handles_disabled_request_timeout(mock_transport):
    requests, _ = mock_transport
    handle = Template.get("demo", request_timeout=0)
    handle.wait_until_ready(timeout=1)
    assert requests[0].extensions["timeout"]["read"] is None
    assert 0 < requests[-1].extensions["timeout"]["read"] <= 1


def test_config_does_not_mutate_caller_headers():
    headers = {"X-Custom": "value"}
    module._config({"headers": headers})
    assert headers == {"X-Custom": "value"}


def test_template_does_not_close_e2b_shared_transport(mock_transport):
    from e2b.api.client_sync import get_transport

    shared = get_transport(ConnectionConfig())
    closed = []
    shared.close = lambda: closed.append(True)
    Template.get("demo")
    Template.get("demo")
    assert not closed


@pytest.mark.parametrize(
    "metadata",
    [
        None,
        {},
        {"labels": {}},
        {
            "labels": {"app.kubernetes.io/name": "worker"},
            "annotations": {"description": "free text"},
        },
    ],
)
def test_template_metadata_workflow(mock_transport, metadata):
    requests, responder = mock_transport
    expected = metadata or {}

    def serve(request):
        if request.method == "POST":
            assert json.loads(request.content)["metadata"] == metadata
            return httpx.Response(201, json=summary(metadata=expected))
        if request.url.path == "/v1/templates":
            return httpx.Response(
                200,
                json=[
                    summary("Ready", metadata=expected),
                    summary("Building", name="other", metadata=expected),
                ],
            )
        return httpx.Response(200, json=summary("Ready", metadata=expected))

    responder[0] = serve
    handle = Template.build(name="demo", spec=minimal_spec(), metadata=metadata)
    assert handle.metadata == expected
    if metadata and metadata.get("labels"):
        handle.metadata["labels"]["app.kubernetes.io/name"] = "changed"
        assert metadata["labels"]["app.kubernetes.io/name"] == "worker"
    handle.wait_until_ready(timeout=2, interval=0.01)
    assert handle.metadata == expected
    assert Template.get("demo").metadata == expected
    assert [item.metadata for item in Template.list()] == [expected, expected]


@pytest.mark.parametrize(
    "metadata",
    [
        "scalar",
        [],
        {"name": "other"},
        {"namespace": "team"},
        {"uid": "fake"},
        {"ownerReferences": []},
        {"finalizers": []},
        {"Labels": {}},
        {"labels": None},
        {"annotations": []},
        {"labels": {1: "value"}},
        {"labels": {"app": 1}},
        {"annotations": {"app": None}},
        {"labels": {"agents.kruise.io/sandbox-id": "fake"}},
        {"annotations": {"sandbox.agents.kruise.io/hash-immutable-part": "fake"}},
        {"annotations": {"E2B.AGENTS.KRUISE.IO/secret": "fake"}},
    ],
)
def test_template_metadata_rejected_before_http(mock_transport, metadata):
    requests, _ = mock_transport
    with pytest.raises((TypeError, ValueError)):
        Template.build(name="demo", spec=minimal_spec(), metadata=metadata)
    assert requests == []


@pytest.mark.parametrize(
    "metadata",
    [
        None,
        [],
        {"namespace": "team"},
        {"labels": {"app": None}},
        {"annotations": {"agents.kruise.io/template-allocation": "secret"}},
    ],
)
def test_template_invalid_response_metadata(mock_transport, metadata):
    _, responder = mock_transport
    responder[0] = lambda request: httpx.Response(
        200, json=summary("Ready", metadata=metadata)
    )
    with pytest.raises(TemplateProtocolError):
        Template.get("demo")


def test_template_metadata_omitted_and_unset(mock_transport):
    requests, responder = mock_transport
    responder[0] = lambda request: httpx.Response(201, json=summary())
    for kwargs in ({}, {"metadata": UNSET}):
        handle = Template.build(name="demo", spec=minimal_spec(), **kwargs)
        assert "metadata" not in json.loads(requests[-1].content)
        assert handle.metadata == {}
