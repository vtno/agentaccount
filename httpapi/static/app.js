"use strict";

htmx.config.getCacheBusterParam = true;
htmx.config.historyCacheSize = 0;
htmx.config.refreshOnHistoryMiss = true;

document.addEventListener("submit", event => {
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
