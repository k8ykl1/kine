### Objective
Design and implement the **default theme** and a **fully modular theming architecture** for the desktop UI.

Do not hardcode visual styling into layout or widget logic. Inspect the existing codebase first, understand how the UI currently renders and hot-reloads, and architect the cleanest native implementation that fits our stack.

---

### 1. Default Theme Philosophy: "Dark Mode Chassis"
The default experience should feel like a **precision-engineered hardware instrument**—minimalist, dark, tactile, and calm during long sessions. Think matte anodized aluminum, recessed displays, crisp hairline seams, and purposeful status indicators rather than flashy neon or flat generic dark mode.

* **Surface Hierarchy (Depth via Tone & Hairlines, Not Heavy Shadows):**
  * Establish distinct tonal layers: a deep matte outer frame (the chassis), a slightly elevated primary workspace, recessed wells for inputs/terminals/code diffs, and subtle raised surfaces for floating palettes or approval cards.
  * Use crisp, low-contrast 1px hairline borders to define structural zones instead of heavy drop shadows or glowing outlines.
* **Color Semantics:**
  * Base palette: neutral, cool-to-balanced dark grays/charcoals with zero muddy brown tints.
  * Text hierarchy: high-contrast off-white for primary reading, muted slate for metadata/timestamps, and dim graphite for disabled states or subtle guides.
  * Accent & Status Signals: restrain color to functional meaning. Use one sharp, deliberate primary accent for focus/selection, and distinct, desaturated-yet-clear semantic signals for bot activity, running processes, diffs (add/remove), warnings, and Trust Gate approval prompts.
* **Tactile & Functional Polish:**
  * Interactive elements should feel mechanical and immediate—subtle surface shifts on hover, crisp focus rings for keyboard navigation, and unmistakable active states.
  * The 4 core message blocks (markdown, terminal, diff, approval) must each have a clear visual identity while belonging to the same cohesive chassis.

---

### 2. Modularity Philosophy (5 Independent Pillars)
Users and theme authors must be able to swap the entire look—or mix and match individual layers—directly from the GUI or user config files, with instant live reload and zero restart.

Decouple the visual system into **five independent, swappable modules** that UI components consume strictly through semantic references:

1. **Palette & Surfaces (Themes):**
   * Components never request raw colors; they request semantic roles (e.g., surface levels, border weights, text tiers, accent, status, diff/terminal semantics).
   * Support partial overrides so a user can inherit from the default Dark Mode Chassis and tweak only a few tokens without rewriting a full theme.
2. **Shapes & Geometry:**
   * Abstract corner radii, border thicknesses, spacing multipliers, and divider styles into a swappable geometry layer.
   * This allows the same UI to shift effortlessly between sharp/industrial, softly rounded, brutalist, or ultra-compact layouts—while playing cleanly with our density presets (`compact`, `comfortable`, `zen`).
3. **Typography & Fonts:**
   * Decouple font families, weight mappings, size scales, and line heights from components.
   * Separate at least three typographic roles: **UI prose**, **monospace** (terminals, diffs, code), and **display/headers**, with graceful fallback handling if a user-selected font is missing.
4. **Iconography:**
   * Components reference icons strictly by semantic intent (e.g., channel, bot, approve, kill, terminal, settings)—never by hardcoded glyphs or asset paths.
   * Design the icon layer so entire icon packs (minimal line, solid, geometric, ASCII/nerd-font, or custom sets) can be registered and swapped in the GUI independently of the color theme.
5. **Motion & Animations:**
   * Centralize timing curves, duration scales, and transition behaviors (hover fades, panel slides, command palette pop-ins, streaming/activity indicators).
   * Support swappable motion profiles—from snappy/instant (zero-latency feel) to smooth/fluid—plus a clean reduced-motion / no-animation mode.

---

### 3. GUI Discovery, Switching & Resilience
* **Live GUI Customization:** Expose a clean way in the GUI (and command palette) to browse, preview, and switch themes, icon packs, shape profiles, font stacks, and animation presets in real time.
* **Drop-in Extensibility:** Adding a new theme or modular pack should only require dropping a self-contained definition into the user's customization directory—no edits to core UI files required.
* **Graceful Fallbacks:** If a custom theme or pack is incomplete, malformed, or references a missing font/icon, fall back cleanly to the Dark Mode Chassis defaults without crashing, freezing, or breaking layout.

---

### 4. Engineering Guardrails
* **Inspect First:** Align your design with the existing C99/LuaJIT/Clay/SDL3 boundaries and hot-reload loop already in the repo.
* **Stay Lightweight:** Preserve our core constraints—fast startup, low RAM/CPU footprint, and near-instant hot-reloading.
* **No Visual Leakage:** Layout and state logic should remain completely unaware of *how* a theme looks; they only describe *what* is being rendered.