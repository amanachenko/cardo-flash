// Documentation navigation, search and code copy.
(() => {
  const body = document.body;
  const menu = document.getElementById("menu");
  const sidebar = document.getElementById("sidebar");
  const overlay = document.getElementById("overlay");
  const close = document.getElementById("side-close");

  const setOpen = (open) => {
    body.classList.toggle("nav-open", open);
    if (menu) menu.setAttribute("aria-expanded", String(open));
  };

  if (menu) menu.addEventListener("click", () => setOpen(!body.classList.contains("nav-open")));
  if (overlay) overlay.addEventListener("click", () => setOpen(false));
  if (close) close.addEventListener("click", () => setOpen(false));
  document.addEventListener("keydown", (event) => {
    if (event.key === "Escape") setOpen(false);
  });

  sidebar?.querySelectorAll("a").forEach((link) => {
    link.addEventListener("click", () => setOpen(false));
  });

  const filter = document.getElementById("filter");
  const empty = document.getElementById("side-empty");
  if (filter) {
    filter.addEventListener("input", () => {
      const query = filter.value.trim().toLowerCase();
      let visible = 0;
      sidebar.querySelectorAll(".side-group").forEach((group) => {
        let groupVisible = 0;
        group.querySelectorAll("a").forEach((link) => {
          const text = (link.textContent + " " + link.getAttribute("href")).toLowerCase();
          const show = text.includes(query);
          link.style.display = show ? "" : "none";
          if (show) groupVisible += 1;
        });
        group.style.display = groupVisible ? "" : "none";
        visible += groupVisible;
      });
      if (empty) empty.style.display = visible ? "none" : "block";
    });
  }

  document.querySelectorAll("pre").forEach((pre) => {
    const button = document.createElement("button");
    button.className = "copy";
    button.type = "button";
    button.textContent = "Copy";
    button.addEventListener("click", async () => {
      const code = pre.querySelector("code");
      const text = code ? code.innerText : pre.innerText;
      try {
        await navigator.clipboard.writeText(text);
        button.textContent = "Copied";
        button.classList.add("done");
        setTimeout(() => {
          button.textContent = "Copy";
          button.classList.remove("done");
        }, 1600);
      } catch {
        button.textContent = "Select all";
      }
    });
    pre.appendChild(button);
  });

  const links = Array.from(document.querySelectorAll(".toc a"));
  const sections = links
    .map((link) => document.querySelector(link.getAttribute("href")))
    .filter(Boolean);
  if ("IntersectionObserver" in window && sections.length) {
    const observer = new IntersectionObserver(
      (entries) => {
        const visible = entries
          .filter((entry) => entry.isIntersecting)
          .sort((a, b) => a.boundingClientRect.top - b.boundingClientRect.top)[0];
        if (!visible) return;
        links.forEach((link) => {
          link.classList.toggle("active", link.getAttribute("href") === "#" + visible.target.id);
        });
      },
      { rootMargin: "-80px 0px -65% 0px", threshold: [0, 1] }
    );
    sections.forEach((section) => observer.observe(section));
  }
})();
