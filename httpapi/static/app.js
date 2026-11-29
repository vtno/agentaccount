"use strict";

htmx.config.getCacheBusterParam = true;
htmx.config.historyCacheSize = 0;
htmx.config.refreshOnHistoryMiss = true;

document.addEventListener("click", event => {
  const cancel = event.target.closest("[data-close-create]");
  if (!cancel) return;
  const panel = cancel.closest("details");
  if (!panel) return;
  panel.open = false;
  panel.querySelector(":scope > summary")?.focus();
});

htmx.onLoad(element => {
  const list = element.matches("[data-list-table]") ? element : element.querySelector("[data-list-table]");
  const panel = list?.querySelector("[data-list-columns]");
  const table = list?.querySelector(".list-table table");
  if (!panel?.hidden || !table) return;

  const key = "kimi:list-columns:" + JSON.stringify([list.dataset.tableCompany, list.dataset.tableUser, list.dataset.listTable]);
  configureTableColumns(panel, table, key);
});

function configureTableColumns(panel, table, key) {
  let saved;
  try {
    saved = JSON.parse(localStorage.getItem(key));
  } catch {
    // Use the defaults when storage is unavailable.
  }
  const fields = panel.querySelector("fieldset");
  const headers = Array.from(table.tHead.rows[0].cells);
  const rows = Array.from(table.tBodies).flatMap(body => Array.from(body.rows));
  const fullRows = rows.filter(row => row.cells.length === headers.length);
  const spanningRows = rows.filter(row => row.cells.length === 1 && row.cells[0].colSpan === headers.length);
  const columns = headers.slice(1).map((header, index) => {
    const label = document.createElement("label");
    label.className = "payable-column-option";
    const input = document.createElement("input");
    input.type = "checkbox";
    input.value = header.textContent.trim();
    input.defaultChecked = !header.hasAttribute("data-column-optional");
    input.checked = Array.isArray(saved) ? saved.includes(input.value) : input.defaultChecked;
    label.append(input, input.value);
    fields.append(label);
    return {input, cells: [header, ...fullRows.map(row => row.cells[index + 1])]};
  });
  const apply = () => {
    for (const {input, cells} of columns) {
      for (const cell of cells) cell.hidden = !input.checked;
    }
    const visible = columns.filter(({input}) => input.checked);
    for (const row of spanningRows) row.cells[0].colSpan = visible.length + 1;
    return visible.map(({input}) => input.value);
  };
  const save = () => {
    const visible = apply();
    try {
      localStorage.setItem(key, JSON.stringify(visible));
    } catch {
      // The current selection still applies to the visible table.
    }
  };
  panel.addEventListener("change", save);
  panel.querySelector("[data-reset-list-columns]").addEventListener("click", () => {
    for (const {input} of columns) input.checked = input.defaultChecked;
    save();
  });
  apply();
  panel.hidden = false;
}

htmx.onLoad(element => {
  const results = element.matches("#payable-results") ? element : element.querySelector("#payable-results");
  const settings = results?.querySelector("[data-payable-columns]");
  if (!settings || !settings.hidden) {
    return;
  }

  const {payableCompany, payableUser} = results.dataset;
  const preferenceKey = "kimi:payable-columns:" + JSON.stringify([payableCompany, payableUser]);
  const choices = Array.from(settings.querySelectorAll("[data-payable-column-toggle]"));
  const cells = results.querySelectorAll("[data-payable-column]");
  const updateColumns = () => {
    const visible = new Set(choices.filter(choice => choice.checked).map(choice => choice.value));
    for (const cell of cells) {
      cell.hidden = !visible.has(cell.dataset.payableColumn);
    }
    return [...visible];
  };
  const saveColumns = () => {
    const visible = updateColumns();
    try {
      localStorage.setItem(preferenceKey, JSON.stringify(visible));
    } catch {
      // Keep the current view usable when browser storage is unavailable.
    }
  };

  try {
    const saved = JSON.parse(localStorage.getItem(preferenceKey));
    if (Array.isArray(saved)) {
      for (const choice of choices) {
        choice.checked = saved.includes(choice.value);
      }
    }
  } catch {
    // Use the default columns when browser storage cannot be read.
  }
  updateColumns();
  settings.addEventListener("change", saveColumns);
  settings.querySelector("#reset-payable-columns").addEventListener("click", () => {
    for (const choice of choices) {
      choice.checked = choice.defaultChecked;
    }
    saveColumns();
  });
  settings.hidden = false;
});

let tableOptionsCount = 0;
htmx.onLoad(element => {
  const tables = element.matches("table") ? [element] : element.querySelectorAll("table");
  for (const table of tables) {
    if (table.hasAttribute("data-table-enhanced") || table.tHead?.rows.length !== 1) continue;
    const headers = Array.from(table.tHead.rows[0].cells);
    const rows = Array.from(table.tBodies).flatMap(body => Array.from(body.rows));
    if (headers.some(cell => cell.colSpan !== 1 || cell.rowSpan !== 1) ||
        rows.some(row => row.cells.length !== headers.length &&
          !(row.cells.length === 1 && row.cells[0].colSpan === headers.length))) continue;

    table.setAttribute("data-table-enhanced", "");
    if (headers.length > 1 && !table.closest("[data-table-summary], .list-table, .payable-ledger")) {
      const toolbar = document.getElementById("table-column-options-template").content.cloneNode(true);
      const button = toolbar.querySelector("button[popovertarget]");
      const panel = toolbar.querySelector("[popover]");
      panel.id = "table-column-options-" + ++tableOptionsCount;
      button.setAttribute("popovertarget", panel.id);
      const close = panel.querySelector("[popovertargetaction]");
      close.setAttribute("popovertarget", panel.id);
      const heading = panel.querySelector("h3");
      heading.id = panel.id + "-title";
      panel.setAttribute("aria-labelledby", heading.id);
      const wrapper = table.closest(".table-wrap");
      const section = table.closest("section");
      const identity = table.id || section?.id || section?.querySelector("h2, h3")?.textContent.trim();
      const card = table.closest(".card");
      const cardHeading = card?.querySelector(":scope > h2, :scope > h3");
      const cardTables = Array.from(card?.querySelectorAll("table:not([data-table-summary])") || [])
        .filter(candidate => candidate.closest(".card") === card);
      if (cardHeading && cardTables.length === 1 && table.closest("details") === cardHeading.closest("details") &&
          !card.querySelector(".search-bar")) {
        const header = document.createElement("div");
        header.className = "table-card-header";
        cardHeading.before(header);
        header.append(cardHeading, toolbar);
      } else {
        (wrapper || table).before(toolbar);
      }
      const key = "kimi:table-columns:" + JSON.stringify([location.pathname, identity, headers.map(cell => cell.textContent.trim())]);
      configureTableColumns(panel, table, key);
    }

    const dateIndex = headers.findIndex(cell =>
      /^(?:date(?: \/ method)?|document date|due date|effective dates|allocated at|period(?: & basis)?)$/i.test(cell.textContent.trim()));
    if (dateIndex === -1) continue;
    headers[0].setAttribute("data-table-primary", "");
    for (const row of [table.tHead.rows[0], ...rows]) {
      if (row.cells.length !== headers.length) continue;
      const date = row.cells[dateIndex];
      date.setAttribute("data-table-date", "");
      if (dateIndex > 0) row.prepend(date);
    }
  }
});


document.addEventListener("submit", event => {
  if (event.submitter?.id === "apply-payable-options") {
    document.getElementById("payable-options").hidePopover?.();
  }
  const form = event.target;
  if (!(form instanceof HTMLFormElement) || !form.hasAttribute("data-pending-form")) {
    return;
  }
  if ((form.id.startsWith("incoming-payment-") || form.id === "export-builder") && !event.submitter?.hasAttribute("data-pending-submit")) {
    return;
  }
  if (form.dataset.pending === "true") {
    event.preventDefault();
    return;
  }

  form.dataset.pending = "true";
  form.setAttribute("aria-busy", "true");
  form.querySelector("[data-pending-submit]").disabled = true;
  const pendingMessages = {
    "purchase-issue-form": "Issuing purchase order…",
    "purchase-receiving-form": "Recording goods receipt…",
    "purchase-close-form": "Closing purchase order…",
    "purchase-void-form": "Voiding purchase order…",
    "sales-issue-form": "Issuing sales document…",
    "sales-accept-form": "Accepting quotation…",
    "sales-reject-form": "Rejecting quotation…",
    "sales-convert-form": "Converting quotation to invoice…",
    "sales-void-form": "Voiding sales document…",
    "company-settings-form": "Saving company profile…",
    "numbering-settings-form": "Saving numbering…",
    "contact-create-form": "Creating contact…",
    "items-create-form": "Creating item…",
    "projects-create-form": "Creating project…",
    "categories-create-form": "Creating category…",
    "payment-accounts-create-form": "Creating payment account…",
    "incoming-payment-form": "Recording incoming payment…",
    "incoming-payment-reverse-form": "Appending incoming payment reversal…",
    "export-builder": "Generating XLSX…"
  };
  document.getElementById(form.dataset.pendingStatus).textContent = pendingMessages[form.id];
}, true);
