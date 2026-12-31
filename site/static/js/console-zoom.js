(function () {
  var dialog = document.getElementById("console-lightbox");
  var carousel = document.querySelector("[data-console-carousel]");
  var slides = carousel ? Array.from(carousel.querySelectorAll(".console-screen")) : [];
  var dots = Array.from(document.querySelectorAll("[data-carousel-to]"));
  var previous = document.querySelector("[data-carousel-prev]");
  var next = document.querySelector("[data-carousel-next]");
  var status = document.querySelector(".console-carousel-status");
  var current = 0;
  var scrollTimer;
  var reducedMotion = window.matchMedia("(prefers-reduced-motion: reduce)").matches;
  var image = dialog && dialog.querySelector(".console-lightbox-image");
  var title = dialog && dialog.querySelector(".console-lightbox-title");
  var lightboxPrev = dialog && dialog.querySelector("[data-lightbox-prev]");
  var lightboxNext = dialog && dialog.querySelector("[data-lightbox-next]");

  function zoomTrigger(index) {
    return slides[index] && slides[index].querySelector("[data-console-zoom]");
  }

  function showEnlarged(index) {
    var trigger = zoomTrigger(index);
    if (!trigger || !image || !title) return;
    image.src = trigger.dataset.zoomSrc;
    image.alt = trigger.dataset.zoomAlt || "";
    title.textContent = trigger.dataset.zoomTitle || "";
  }

  function selectSlide(index, behavior) {
    if (!slides.length) return;
    current = (index + slides.length) % slides.length;
    if (carousel) {
      var left = current * carousel.clientWidth;
      if (behavior === "auto" || reducedMotion || (dialog && dialog.open)) {
        var previousBehavior = carousel.style.scrollBehavior;
        carousel.style.scrollBehavior = "auto";
        carousel.scrollLeft = left;
        carousel.style.scrollBehavior = previousBehavior;
      } else {
        carousel.scrollTo({ left: left, behavior: "smooth" });
      }
    }
    updateControls();
    if (dialog && dialog.open) showEnlarged(current);
  }

  function updateControls() {
    dots.forEach(function (dot, index) {
      if (index === current) dot.setAttribute("aria-current", "true");
      else dot.removeAttribute("aria-current");
    });
    if (status) status.textContent = (current + 1) + " / " + slides.length;
  }

  if (dialog && image && title && typeof dialog.showModal === "function") {
    document.addEventListener("click", function (event) {
      var trigger = event.target.closest("[data-console-zoom]");
      if (trigger) {
        var slide = trigger.closest(".console-screen");
        var index = slides.indexOf(slide);
        if (index < 0) index = 0;
        selectSlide(index, "auto");
        showEnlarged(current);
        dialog.showModal();
        return;
      }

      if (event.target === dialog) dialog.close();
    });

    if (lightboxPrev) lightboxPrev.addEventListener("click", function () {
      selectSlide(current - 1, "auto");
    });
    if (lightboxNext) lightboxNext.addEventListener("click", function () {
      selectSlide(current + 1, "auto");
    });

    dialog.addEventListener("keydown", function (event) {
      if (!dialog.open) return;
      if (event.key === "ArrowLeft") {
        event.preventDefault();
        selectSlide(current - 1, "auto");
      } else if (event.key === "ArrowRight") {
        event.preventDefault();
        selectSlide(current + 1, "auto");
      }
    });
  }

  if (!carousel) return;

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
    if (dialog && dialog.open) return;
    window.clearTimeout(scrollTimer);
    scrollTimer = window.setTimeout(function () {
      if (dialog && dialog.open) return;
      var nextIndex = Math.max(0, Math.min(slides.length - 1, Math.round(carousel.scrollLeft / carousel.clientWidth)));
      if (Math.abs(carousel.scrollLeft - nextIndex * carousel.clientWidth) > 2) return;
      current = nextIndex;
      updateControls();
    }, 80);
  });

  if (dialog) {
    dialog.addEventListener("close", function () {
      selectSlide(current, "auto");
    });
  }
})();
