import assert from "node:assert/strict";
import { test } from "node:test";
import { withCompleted } from "./taskmessage.ts";

test("withCompleted adds the completed run steps to the message", () => {
  assert.equal(withCompleted("4711 saved.", undefined), "4711 saved.");
  assert.equal(withCompleted("4711 saved.", []), "4711 saved.");
  assert.equal(
    withCompleted("4711 saved.", [{ run: "123", workflow: "MAINTAIN_ITEM", step: "ITEM_TYPE", title: "Select Item Type" }]),
    `4711 saved, workflow 123 step "Select Item Type" is completed.`,
  );
  assert.equal(
    withCompleted("Assign handling unit types: 4711.", [
      { run: "7", workflow: "W", step: "A", title: "Set measures" },
      { run: "7", workflow: "W", step: "B", title: "Assign Handling Unit types", runDone: true },
      { run: "8", workflow: "V", step: "C", title: "Check" },
    ]),
    `Assign handling unit types: 4711, workflow 7 steps "Set measures", "Assign Handling Unit types" are completed, the workflow is done; workflow 8 step "Check" is completed.`,
  );
});
