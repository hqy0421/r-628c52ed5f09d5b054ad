import {
  bounds,
  button,
  element,
  isConflictStatus,
  labelStatus,
  metric,
  table,
} from "./view.mjs";

function evidenceButton(id, role, range, inspect) {
  const label = role === "before" ? `${id} · no touch` : `${id} · contact`;
  const action = button(id, () => inspect(id));
  action.classList.add("evidence-button", `evidence-${role}`);
  action.setAttribute("aria-label", `${label}; bracket ${bounds(range)}`);
  action.title = `${label}\nInferred touch range ${bounds(range)}`;
  return action;
}

function conflictBadge(conflict) {
  const badge = element("span", "Conflict", "conflict-badge");
  if (conflict) {
    badge.title = conflict.message
      || `Pad ${conflict.pad_signal} disagrees with the video bracket.`;
    badge.setAttribute("role", "img");
  }
  return badge;
}

function pickControl(pick, inspect) {
  const cell = element("span", undefined, "pick-cell");
  const hasEvidence = (pick.brackets || []).length > 0;
  if (pick.signal) {
    cell.append(button(pick.signal, () => inspect(pick.signal)));
  } else if (!hasEvidence) {
    if (pick.candidates?.length) {
      cell.append(element("span", `${labelStatus(pick.status)} (${pick.candidates.length})`, "pick-status"));
    } else {
      cell.append(element("span", labelStatus(pick.status), `pick-status pick-status-${pick.status}`));
    }
  } else {
    cell.append(element("span", labelStatus(pick.status), `pick-status pick-status-${pick.status}`));
  }
  if (hasEvidence) {
    const links = element("span", undefined, "evidence-links");
    for (const bracket of pick.brackets) {
      links.append(
        evidenceButton(bracket.before_signal, "before", bracket.range_ms, inspect),
        evidenceButton(bracket.after_signal, "after", bracket.range_ms, inspect),
      );
    }
    cell.append(links);
  }
  if (pick.conflict) {
    cell.append(conflictBadge(pick.conflict));
  }
  return cell;
}

function statusCell(measurement) {
  const cell = element("span", labelStatus(measurement.status),
    `status-text status-${measurement.status}${isConflictStatus(measurement.status) ? " status-conflict" : ""}`);
  if (measurement.conflict) {
    cell.title = measurement.conflict.message;
    cell.append(conflictBadge(measurement.conflict));
  }
  return cell;
}

function measurementRow(split, kind, measurement, inspect) {
  return [
    split.lane,
    split.leg,
    kind,
    statusCell(measurement),
    bounds(measurement.duration),
    pickControl(measurement.from, inspect),
    pickControl(measurement.to, inspect),
  ];
}

function tally(row) {
  let text = `${row.observed} observed · ${row.missing} missing · ${row.ambiguous} ambiguous`;
  if (row.inferred) {
    text += ` · ${row.inferred} video bracket`;
  }
  if (row.conflict) {
    text += ` · ${row.conflict} conflict`;
  }
  return text;
}

function conflictPanel(conflicts, inspect) {
  if (!conflicts?.length) {
    return null;
  }
  const panel = element("div", undefined, "conflict-panel");
  panel.setAttribute("role", "alert");
  panel.append(element("h3", `Evidence conflicts (${conflicts.length})`));
  const list = element("ul", undefined, "conflict-list");
  for (const conflict of conflicts) {
    const item = element("li", undefined, "conflict-item");
    const head = element("p", undefined, "conflict-head");
    head.append(
      element("strong", `${conflict.lane} · leg ${conflict.leg}: `),
      document.createTextNode(conflict.message),
    );
    const refs = element("span", undefined, "conflict-refs");
    refs.append(
      button(conflict.pad_signal, () => inspect(conflict.pad_signal)),
      evidenceButton(conflict.bracket.before_signal, "before", conflict.bracket.range_ms, inspect),
      evidenceButton(conflict.bracket.after_signal, "after", conflict.bracket.range_ms, inspect),
    );
    item.append(head, refs);
    list.append(item);
  }
  panel.append(list);
  return panel;
}

export function writeOverview(nodes, snapshot, inspect) {
  const {brief, review} = snapshot;
  const s = brief.capture;
  nodes.summary.replaceChildren(
    metric("Start status", labelStatus(brief.start.status)),
    metric("Observations mapped", `${s.mapped} / ${s.observations}`),
    metric("Recorded reference span", bounds(s.reference)),
    metric("Open inspection findings", brief.finding_counts.open),
  );
  const lanes = brief.lanes.map(row => [
    row.lane, row.planned, tally(row.touches), row.planned > 1 ? tally(row.leaves) : null,
    `${row.mapped_total} / ${row.signal_total}`,
  ]);
  nodes.lanes.replaceChildren(table(
    ["Lane", "Planned legs", "Touch picks", "Leave picks", "Mapped signals"],
    lanes, "Lane coverage", "This trial has no planned lanes.",
  ));
  const conflicts = conflictPanel(review.conflicts, inspect);
  nodes.conflicts.replaceChildren(conflicts ?? element("p", "No evidence conflicts.", "empty"));
  const splits = [];
  for (const row of review.splits) {
    splits.push(measurementRow(row, "Swim", row.swim, inspect));
    if (row.exchange) {
      splits.push(measurementRow(row, "Exchange", row.exchange, inspect));
    }
  }
  nodes.splits.replaceChildren(table(
    ["Lane", "Leg", "Measure", "Status", "Time range", "From", "To"],
    splits, "Native splits", "This trial has no split rows.",
  ));
}
