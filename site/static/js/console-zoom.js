(function () {
  var dialog = document.getElementById("console-lightbox");
  if (dialog && typeof dialog.showModal === "function") {
    var image = dialog.querySelector(".console-lightbox-image");
    var title = dialog.querySelector(".console-lightbox-title");

    document.addEventListener("click", function (event) {
      var trigger = event.target.closest("[data-console-zoom]");
      if (trigger) {
        image.src = trigger.dataset.zoomSrc;
        image.alt = trigger.dataset.zoomAlt || "";
        title.textContent = trigger.dataset.zoomTitle || "";
        dialog.showModal();
        return;
      }

      if (event.target === dialog) dialog.close();
    });
  }

  var carousel = document.querySelector("[data-console-carousel]");
  if (!carousel) return;

  var slides = Array.from(carousel.querySelectorAll(".console-screen"));
  var dots = Array.from(document.querySelectorAll("[data-carousel-to]"));
  var previous = document.querySelector("[data-carousel-prev]");
  var next = document.querySelector("[data-carousel-next]");
  var status = document.querySelector(".console-carousel-status");
  var current = 0;
  var scrollTimer;
  var reducedMotion = window.matchMedia("(prefers-reduced-motion: reduce)").matches;

  function selectSlide(index, behavior) {
    current = (index + slides.length) % slides.length;
    carousel.scrollTo({
      left: current * carousel.clientWidth,
      behavior: behavior || (reducedMotion ? "auto" : "smooth"),
    });
    updateControls();
  }

  function updateControls() {
    dots.forEach(function (dot, index) {
      if (index === current) dot.setAttribute("aria-current", "true");
      else dot.removeAttribute("aria-current");
    });
    if (status) status.textContent = (current + 1) + " / " + slides.length;
  }

  if (previous) previous.addEventListener("click", function () {
    selectSlide(current - 1);
  });
  if (next) next.addEventListener("click", function () {
    selectSlide(current + 1);
  });
  dots.forEach(function (dot) {
    dot.addEventListener("click", function () {
      selectSlide(Number(dot.dataset.carouselTo));
    });
  });

  carousel.addEventListener("keydown", function (event) {
    if (event.key === "ArrowLeft") {
      event.preventDefault();
      selectSlide(current - 1);
    } else if (event.key === "ArrowRight") {
      event.preventDefault();
      selectSlide(current + 1);
    }
  });

  carousel.addEventListener("scroll", function () {
    window.clearTimeout(scrollTimer);
    scrollTimer = window.setTimeout(function () {
      current = Math.max(0, Math.min(slides.length - 1, Math.round(carousel.scrollLeft / carousel.clientWidth)));
      updateControls();
    }, 80);
  });
})();
