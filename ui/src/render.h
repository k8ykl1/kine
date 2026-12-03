#ifndef HARNESS_RENDER_H
#define HARNESS_RENDER_H

#include "ui_host.h"
#include "clay.h"

/* Optional visual decoration attached via Clay element userData. */
typedef struct HarnessBoxDecor {
    bool has_sheen;
    Clay_Color sheen_color;
    bool has_shadow;
    Clay_Color shadow_color;
    float shadow_size;
    float shadow_offset_y;
} HarnessBoxDecor;

/* Initializes default system font slot paths with graceful fallbacks. */
void harness_ui_init_default_fonts(HarnessUIHost *host);

/* Updates configured font slots from Lua Font Pack spec (falls back on missing). */
bool harness_ui_apply_font_spec(HarnessUIHost *host, const HarnessFontSpec *spec);

/* Frees all cached TTF_Font handles (call before TTF_Quit). */
void harness_ui_render_shutdown(void);

/* Clay's text measurement callback (registered once at startup). */
Clay_Dimensions harness_ui_measure_text(Clay_StringSlice text,
                                        Clay_TextElementConfig *config,
                                        void *userData);

/* Draws a Clay command array with SDL3 + SDL3_ttf. */
void harness_ui_render(HarnessUIHost *host, Clay_RenderCommandArray *commands);

#endif /* HARNESS_RENDER_H */
