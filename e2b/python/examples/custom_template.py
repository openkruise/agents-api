"""Requires a team key, configured E2B endpoint, and reachable custom port 8081.
This is an opt-in live example, not an automatically executed test.
"""

import argparse
import uuid

from kubernetes import client as k8s
from openkruise_agents import Sandbox, Template, patch_e2b
from openkruise_agents.models import (
    CheckpointStrategy,
    Container,
    RuntimeConfig,
    SandboxTemplateSpec,
)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--http", action="store_true", help="Use local HTTP port forwards")
    parser.add_argument(
        "--substrate-image",
        help="Use a digest-pinned workload with a Substrate-bound API key",
    )
    args = parser.parse_args()
    patch_e2b(https=not args.http, validate_key=False)
    name = "python-demo-" + uuid.uuid4().hex[:8]
    # Only the team API key selects the store. Choose a matching workload.
    if args.substrate_image:
        spec = SandboxTemplateSpec(
            containers=[
                Container(
                    name="main",
                    image=args.substrate_image,
                    command=["sleep", "3600"],
                    resources=k8s.V1ResourceRequirements(
                        limits={"cpu": "1", "memory": "2Gi"}
                    ),
                )
            ],
            checkpoint=CheckpointStrategy(enable=False),
        )
    else:
        spec = SandboxTemplateSpec(
            containers=[Container(name="main", image="python:3.12")],
            runtimes=[RuntimeConfig(name="agent-runtime")],
        )
    sandbox = None
    template = None
    try:
        template = Template.build(name=name, spec=spec)
        if template.status != "Ready":
            template.wait_until_ready(timeout=120, interval=2)
        print(Template.get(name))
        print(Template.list())
        # Ready is the build state of the definition.
        # Instance creation stays on the original Sandbox entrypoint.
        sandbox = Sandbox.create(template=template.id)
    finally:
        if sandbox is not None:
            sandbox.kill()
        if template is not None:
            Template.delete(name)
        # A failed POST can leave partial resources. Inspect the failure and
        # explicitly clean up the reserved name; never delete a pre-existing
        # template just because build returned 409.


if __name__ == "__main__":
    main()
