"use strict";

htmx.config.getCacheBusterParam = true;
htmx.config.historyCacheSize = 0;
htmx.config.refreshOnHistoryMiss = true;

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
