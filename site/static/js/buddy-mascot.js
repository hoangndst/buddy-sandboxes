(function () {
  var svg = document.querySelector("[data-hero-buddy]");
  if (!svg) return;

  var query = "(prefers-reduced-motion: reduce)";
  var frame = 0;
  var petTimer = 0;

  function motionAllowed() {
    return !window.matchMedia(query).matches;
  }

  function rest() {
    cancelAnimationFrame(frame);
    frame = 0;
    svg.style.removeProperty("--gaze-x");
    svg.style.removeProperty("--gaze-y");
    svg.style.removeProperty("--lean");
  }

  function look(event) {
    if (frame || event.pointerType === "touch" || !motionAllowed()) return;
    frame = requestAnimationFrame(function () {
      frame = 0;
      var box = svg.getBoundingClientRect();
      if (!box.width) return;
      var x = event.clientX - (box.left + box.width / 2);
      var y = event.clientY - (box.top + box.height * 0.4);
      var reach = Math.max(Math.hypot(x, y), 1);
      var pull = Math.min(reach / 200, 1) * 11;
      svg.style.setProperty("--gaze-x", ((x / reach) * pull).toFixed(1) + "px");
      svg.style.setProperty("--gaze-y", ((y / reach) * pull * 0.8).toFixed(1) + "px");
      svg.style.setProperty("--lean", ((x / reach) * (pull / 11) * 2.5).toFixed(2) + "deg");
    });
  }

  function pet() {
    svg.setAttribute("data-mood", "happy");
    window.clearTimeout(petTimer);
    petTimer = window.setTimeout(function () {
      svg.setAttribute("data-mood", "idle");
    }, 1800);
  }

  window.addEventListener("pointermove", look, { passive: true });
  document.documentElement.addEventListener("pointerleave", rest);
  window.matchMedia(query).addEventListener("change", function () {
    if (!motionAllowed()) rest();
  });
  svg.addEventListener("click", pet);
})();
