#ifndef HARNESS_RENDER_H
#define HARNESS_RENDER_H

#include "ui_host.h"
#include "clay.h"

/* Clay's text measurement callback (registered once at startup). */
Clay_Dimensions harness_ui_measure_text(Clay_StringSlice text,
                                        Clay_TextElementConfig *config,
                                        void *userData);

/* Draws a Clay command array with SDL3 + SDL3_ttf. */
void harness_ui_render(HarnessUIHost *host, Clay_RenderCommandArray *commands);

#endif /* HARNESS_RENDER_H */
