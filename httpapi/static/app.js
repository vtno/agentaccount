"use strict";

htmx.config.getCacheBusterParam = true;
htmx.config.historyCacheSize = 0;
htmx.config.refreshOnHistoryMiss = true;

document.addEventListener("submit", event => {
  const form = event.target;
  if (!(form instanceof HTMLFormElement) || form.id !== "purchase-issue-form") {
    return;
  }
  if (form.dataset.pending === "true") {
    event.preventDefault();
    return;
  }

  form.dataset.pending = "true";
  form.setAttribute("aria-busy", "true");
  form.querySelector("#confirm-issue-purchase").disabled = true;
  document.querySelector("#purchase-issue-pending").textContent = "Issuing purchase order…";
}, true);
