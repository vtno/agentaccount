"use strict";

htmx.config.getCacheBusterParam = true;
htmx.config.historyCacheSize = 0;
htmx.config.refreshOnHistoryMiss = true;

document.addEventListener("submit", event => {
  const form = event.target;
  if (!(form instanceof HTMLFormElement) || !form.hasAttribute("data-pending-form")) {
    return;
  }
  if (form.dataset.pending === "true") {
    event.preventDefault();
    return;
  }

  form.dataset.pending = "true";
  form.setAttribute("aria-busy", "true");
  form.querySelector("[data-pending-submit]").disabled = true;
  document.getElementById(form.dataset.pendingStatus).textContent =
    form.id === "purchase-receiving-form" ? "Recording goods receipt…" : "Issuing purchase order…";
}, true);
