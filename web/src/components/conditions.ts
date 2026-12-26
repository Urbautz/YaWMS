// The condition fields of plausibility rules (base.rule when and require)
// and of workflows (base.workflowtrigger when, base.workflowstep condition):
// edited with the filter bar in rule mode, shown in words.
//
// A condition is of the list the rule is for. Besides that list's fields it
// may use those of the records they refer to, up to maxHops references away:
// they become fields of their own here, e.g. itemType.assignable, titled
// "Item type › Assignable". The lists whose records refer to the list's
// records (its relations) can be counted.

import { type CountTarget, describe, emptyFilter, fieldMap } from "../grid/filter.ts";
import type { RuleSyntax } from "../grid/filterexpr.ts";
import { strings as filterStrings, type YawmsFilterBar } from "../grid/filterbar.ts";
import { icon } from "../grid/popup.ts";
import type { ConditionFields, ListFields } from "../grid/record.ts";
import type { DataSource, FieldDef, FilterGroup, FilterNode, Limits } from "../grid/types.ts";
import { isGroup } from "../grid/types.ts";
import { loadListMeta, remoteSource } from "./listview.ts";

/** References a field of a condition may lead through (server: rules.go maxHops). */
const maxHops = 3;

/** What a condition of a list can use. */
interface RuleContext {
  fields: FieldDef[];
  rule: RuleSyntax;
  limits: Limits;
  source: DataSource;
}

const contexts = new Map<string, Promise<RuleContext | undefined>>();

/** The fields, counts and values of conditions of list; undefined if it cannot be read. Kept for the session. */
function ruleContext(list: string): Promise<RuleContext | undefined> {
  let p = contexts.get(list);
  if (!p) {
    p = buildContext(list).catch(() => undefined);
    contexts.set(list, p);
  }
  return p;
}

async function buildContext(list: string): Promise<RuleContext | undefined> {
  const metas = new Map<string, Promise<Awaited<ReturnType<typeof loadListMeta>>>>();
  const meta = (id: string) => {
    let m = metas.get(id);
    if (!m) {
      m = loadListMeta(id).catch(() => undefined);
      metas.set(id, m);
    }
    return m;
  };
  const root = await meta(list);
  if (!root) return undefined;

  // The fields, and where the values of each come from (list and field there).
  const fields: FieldDef[] = [];
  const origin = new Map<string, { list: string; field: string }>();
  const add = async (prefix: string, titlePrefix: string, of: FieldDef[], ofList: string, hops: number): Promise<void> => {
    for (const f of of) {
      const name = prefix + f.name;
      fields.push(prefix ? { ...f, name, title: `${titlePrefix}${f.title}`, readOnly: true } : f);
      origin.set(name, { list: ofList, field: f.name });
    }
    if (hops >= maxHops) return;
    for (const f of of) {
      if (f.type !== "code" || !f.refersTo) continue;
      const target = await meta(f.refersTo);
      if (target) await add(`${prefix}${f.name}.`, `${titlePrefix}${f.title} › `, target.fields, target.id, hops + 1);
    }
  };
  await add("", "", root.fields, list, 0);

  const counts: CountTarget[] = [];
  for (const r of root.related ?? []) {
    const m = await meta(r.list);
    if (m) counts.push({ ref: `${r.list}:${r.field}`, title: r.title, fields: m.fields });
  }

  // Suggestions of values: from the list the field is of, without a filter.
  const sources = new Map<string, DataSource>();
  const sourceOf = (id: string) => {
    let s = sources.get(id);
    if (!s) {
      s = remoteSource(id);
      sources.set(id, s);
    }
    return s;
  };
  const base = sourceOf(list);
  const source: DataSource = {
    ...base,
    values: (field, _filter, search, prefix, signal) => {
      const o = origin.get(field);
      return o ? sourceOf(o.list).values(o.field, undefined, search, prefix, signal) : Promise.resolve([]);
    },
  };
  return { fields, rule: { counts }, limits: root.limits, source };
}

/** A stored condition as the root group of the filter bar. */
function toGroup(json: string | null): FilterGroup {
  if (!json) return emptyFilter();
  try {
    const n = JSON.parse(json) as FilterNode;
    return isGroup(n) && n.op === "and" && !n.not ? n : { op: "and", items: [n] };
  } catch {
    return emptyFilter();
  }
}

/** The properties of a list and the records its reference fields may name (RecordConfig.listFields). */
export async function listFields(list: string): Promise<ListFields | undefined> {
  const meta = await loadListMeta(list);
  if (!meta) return undefined;
  const source = remoteSource(list);
  return { fields: meta.fields, ...(source.targets ? { targets: source.targets } : {}) };
}

export const conditionFields: ConditionFields = {
  editor(list, value, onChange) {
    const box = document.createElement("div");
    box.className = "rec-conditionbox";
    void ruleContext(list).then((ctx) => {
      if (!ctx) {
        box.textContent = value ?? "—";
        return;
      }
      const bar = document.createElement("yawms-filterbar") as YawmsFilterBar;
      bar.classList.add("fb-rule");
      bar.configure({ fields: ctx.fields, source: ctx.source, limits: ctx.limits, searchFields: [], filter: toGroup(value), rule: ctx.rule });
      bar.addEventListener("change", () => {
        const f = bar.value.filter;
        onChange(f.items.length > 0 ? JSON.stringify(f) : null);
      });
      box.replaceChildren(bar);
    });
    return box;
  },

  placeholder() {
    const box = document.createElement("div");
    box.className = "rec-conditionbox";
    const b = document.createElement("button");
    b.type = "button";
    b.className = "fb-filterbutton";
    b.disabled = true;
    const label = document.createElement("span");
    label.className = "btn-text";
    label.textContent = filterStrings.filter;
    b.append(icon("filter_list", "icon-sm"), label);
    box.append(b);
    return box;
  },

  async text(list, value) {
    const ctx = await ruleContext(list);
    return describe(toGroup(value), fieldMap(ctx?.fields ?? []), false, ctx?.rule.counts ?? []);
  },
};
