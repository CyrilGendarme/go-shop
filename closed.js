// go-shop "coming soon" mode: served by the shop server while no payment
// provider is configured. Disables every add-to-cart form of the page:
// go-shop's [data-shop-add] and sites' own [data-add-to-cart].
(function () {
  "use strict";
  var me = document.currentScript || {};
  var data = me.dataset || {};
  var label = data.label || "Coming soon";
  var note = data.note || "";
  var FORMS = "[data-shop-add], [data-add-to-cart], [data-shop-closed-form]";
  var BUTTONS = "button[type=submit], button:not([type]), input[type=submit], [data-shop-buy-button]";
  document.documentElement.setAttribute("data-shop-closed", "");

  function lock(btn) {
    if (!btn.disabled) btn.disabled = true;
    if (btn.getAttribute("aria-disabled") !== "true") btn.setAttribute("aria-disabled", "true");
    if (btn.tagName === "INPUT") { if (btn.value !== label) btn.value = label; }
    else if (btn.textContent !== label) btn.textContent = label;
    btn.style.cursor = "not-allowed";
    btn.style.opacity = "0.55";
  }

  function apply(form) {
    var buttons = form.querySelectorAll(BUTTONS);
    for (var i = 0; i < buttons.length; i++) lock(buttons[i]);
    if (note && !form.querySelector("[data-shop-closed-note]")) {
      var p = document.createElement("p");
      p.setAttribute("data-shop-closed-note", "");
      p.setAttribute("role", "status");
      p.textContent = note + " ";
      p.style.margin = "0.6em 0 0";
      p.style.fontSize = "0.9em";
      p.style.opacity = "0.8";
      form.appendChild(p);
    }
  }

  function applyAll() {
    var forms = document.querySelectorAll(FORMS);
    for (var i = 0; i < forms.length; i++) apply(forms[i]);
  }

  // Block adding to the cart before any site script sees the event.
  window.addEventListener("submit", function (e) {
    if (e.target && e.target.closest && e.target.closest(FORMS)) {
      e.preventDefault();
      e.stopImmediatePropagation();
    }
  }, true);
  window.addEventListener("click", function (e) {
    var b = e.target && e.target.closest && e.target.closest(BUTTONS);
    if (b && b.closest(FORMS)) {
      e.preventDefault();
      e.stopImmediatePropagation();
    }
  }, true);

  function start() {
    applyAll();
    // Site scripts re-enable buttons when an option changes (variants, stock): lock them again.
    if (window.MutationObserver) {
      var busy = false;
      new MutationObserver(function () {
        if (busy) return;
        busy = true;
        applyAll();
        busy = false;
      }).observe(document.body, { subtree: true, childList: true, characterData: true, attributes: true, attributeFilter: ["disabled"] });
    }
  }
  if (document.readyState === "loading") document.addEventListener("DOMContentLoaded", start);
  else start();
})();
