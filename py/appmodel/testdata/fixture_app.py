"""A small graph application on the core, used by the tests and launched as a
plain MCP stdio server by the UB8 driver: python fixture_app.py.

shape says where the application's commit point fires. plain: after the
handler, at the core's own commit. inside: the handler commits itself, as a
Pinia $onAction after or a React store notification does (FAC-M3). page: the
handler hands the change to another thread, which commits with call.commit(),
and waits for it, as a bridge to a page does (W3-15). meanwhile, when given,
runs after node.set_widget's change while the handler still runs: the person
keeps working during a long handler (FAC-M13)."""

import os
import sys
import threading

sys.path.insert(0, os.path.dirname(os.path.dirname(os.path.dirname(os.path.abspath(__file__)))))

from appmodel import Refuse, Registry, serve  # noqa: E402

SHAPES = ("plain", "inside", "page")


def build(instance="i1", shape="plain", meanwhile=None):
    nodes = {"5": {"steps": 20, "api_key": "sk-hidden"}, "7": {"steps": 10, "api_key": ""}}
    queued = []
    registry = Registry(instance, extensions=["proposal", "undo", "async"],
                        bounds={"pending_proposals": 2, "retained_revisions": 16}, library=os.environ["OA_APPMODEL_TEST_LIBRARY"])

    def read():
        entities = [{"id": i, "kind": "node", "label": "Node " + i, "properties": dict(p)}
                    for i, p in nodes.items()]
        return entities, {"": {"node": sorted(nodes)}}

    def change(call, fn):
        if shape == "plain":
            fn()
        elif shape == "inside":
            fn()
            call.context.commit()
        else:
            done = threading.Event()

            def ui():
                fn()
                call.commit()
                done.set()
            threading.Thread(target=ui).start()
            if not done.wait(5):
                raise RuntimeError("the page did not commit")

    registry.kind("node", {"type": "object"}, secret=["api_key"])
    widget = {"type": "object", "required": ["node", "name", "value"], "additionalProperties": False,
              "properties": {"node": {"type": "string"}, "name": {"type": "string"},
                             "value": {"type": "integer"}}}

    def set_widget(call):
        a = call.arguments
        if a["node"] not in nodes:
            raise Refuse("not_found", "entity")
        if call.mode == "propose":
            return "set %s of node %s to %d" % (a["name"], a["node"], a["value"])
        old = nodes[a["node"]].get(a["name"])
        change(call, lambda: nodes[a["node"]].__setitem__(a["name"], a["value"]))
        if meanwhile:
            meanwhile()

        def undo():
            change(call, lambda: nodes[a["node"]].__setitem__(a["name"], old))
        call.undo = undo
        return {"node": a["node"], a["name"]: a["value"]}

    def inspect(call):
        return {"steps": nodes.get(call.arguments.get("node"), {}).get("steps")}

    def queue(call):
        job = call.context.start_job()
        queued.append(job)
        return job

    def fail(call):
        raise RuntimeError("the fixture's failing command")

    registry.command("node.set_widget", set_widget, "edit", widget, proposable=True, undoable=True)
    registry.command("node.inspect", inspect, "read")
    registry.command("node.queue", queue, "commit", long_running=True)
    registry.command("node.fail", fail, "read")
    ctx = registry.context("w1", read, title="Workflow 1")
    return registry, ctx, nodes, queued


if __name__ == "__main__":
    serve(build()[0], name="fixture", version="1")
