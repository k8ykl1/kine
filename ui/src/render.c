#include "render.h"

#include <math.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

#ifdef _WIN32
#include <windows.h>
#else
#include <dirent.h>
#include <sys/stat.h>
#endif

#define FONT_CACHE_CAP 48
#define TEXT_CACHE_CAP 512
#define CLIP_STACK_CAP 32
#define ARC_SEGS 14
/* Center vertex + up to 4*(ARC_SEGS+1) inner perimeter + same outer AA fringe */
#define RING_MAX_PTS (4 * (ARC_SEGS + 1))
#define FILL_MAX_VERTS (1 + RING_MAX_PTS * 2)
#define FILL_MAX_INDICES (RING_MAX_PTS * 9)
#define BORDER_MAX_VERTS (RING_MAX_PTS * 2)
#define BORDER_MAX_INDICES (RING_MAX_PTS * 6)

typedef struct {
    int slot;
    uint16_t size;
    uint32_t gen;
    TTF_Font *font;
    uint64_t last_used;
} FontCacheEntry;

typedef struct {
    uint64_t hash;
    uint32_t gen;
    uint16_t font_id;
    uint16_t font_size;
    size_t len;
    char *copy;
    TTF_Text *text;
    uint64_t last_frame;
} TextCacheEntry;

static FontCacheEntry g_font_cache[FONT_CACHE_CAP];
static TextCacheEntry g_text_cache[TEXT_CACHE_CAP];
static uint64_t g_font_tick = 0;
static uint64_t g_frame_tick = 0;

/* ----------------------------------------------------------- font discovery */

static bool file_exists(const char *path) {
    if (!path || !*path) {
        return false;
    }
    FILE *f = fopen(path, "rb");
    if (f) {
        fclose(f);
        return true;
    }
    return false;
}

#ifndef _WIN32
static bool search_font_dir(const char *dir, const char *needle, int depth,
                            char *out, size_t cap) {
    if (!dir || depth < 0) {
        return false;
    }
    DIR *d = opendir(dir);
    if (!d) {
        return false;
    }
    struct dirent *ent;
    while ((ent = readdir(d)) != NULL) {
        if (ent->d_name[0] == '.') {
            continue;
        }
        char full[1024];
        snprintf(full, sizeof(full), "%s/%s", dir, ent->d_name);
        struct stat st;
        if (stat(full, &st) != 0) {
            continue;
        }
        if (S_ISDIR(st.st_mode)) {
            if (search_font_dir(full, needle, depth - 1, out, cap)) {
                closedir(d);
                return true;
            }
        } else if (S_ISREG(st.st_mode)) {
            if (strstr(ent->d_name, needle) != NULL &&
                (strstr(ent->d_name, ".ttf") != NULL ||
                 strstr(ent->d_name, ".otf") != NULL ||
                 strstr(ent->d_name, ".ttc") != NULL)) {
                size_t flen = strlen(full);
                if (flen < cap) {
                    memcpy(out, full, flen + 1);
                    closedir(d);
                    return true;
                }
            }
        }
    }
    closedir(d);
    return false;
}
#endif

static bool resolve_font_candidate(const char *home_dir, const char *spec,
                                   char *out, size_t cap) {
    if (!spec || !*spec) {
        return false;
    }
    if (file_exists(spec)) {
        snprintf(out, cap, "%s", spec);
        return true;
    }
#ifndef _WIN32
    char local_fonts[1200];
    if (home_dir && *home_dir) {
        snprintf(local_fonts, sizeof(local_fonts), "%s/.local/share/fonts", home_dir);
        if (search_font_dir(local_fonts, spec, 3, out, cap)) {
            return true;
        }
    }
    const char *roots[] = {"/usr/share/fonts", "/usr/local/share/fonts", "/Library/Fonts", NULL};
    for (int i = 0; roots[i]; i++) {
        if (search_font_dir(roots[i], spec, 3, out, cap)) {
            return true;
        }
    }
#else
    (void)home_dir;
    char win_path[1024];
    snprintf(win_path, sizeof(win_path), "C:\\Windows\\Fonts\\%s", spec);
    if (file_exists(win_path)) {
        snprintf(out, cap, "%s", win_path);
        return true;
    }
#endif
    return false;
}

static void pick_first_existing(const char *env_name, const char *const *candidates,
                                char *out, size_t cap) {
    const char *ov = env_name ? SDL_getenv(env_name) : NULL;
    if (ov && file_exists(ov)) {
        snprintf(out, cap, "%s", ov);
        return;
    }
    for (int i = 0; candidates[i]; i++) {
        if (file_exists(candidates[i])) {
            snprintf(out, cap, "%s", candidates[i]);
            return;
        }
    }
    out[0] = '\0';
}

void harness_ui_init_default_fonts(HarnessUIHost *host) {
    static const char *const sans_reg[] = {
        "/usr/share/fonts/Adwaita/AdwaitaSans-Regular.ttf",
        "/usr/share/fonts/liberation/LiberationSans-Regular.ttf",
        "/usr/share/fonts/droid/DroidSans.ttf",
        "/usr/share/fonts/truetype/dejavu/DejaVuSans.ttf",
        "/usr/share/fonts/TTF/DejaVuSans.ttf",
        "/System/Library/Fonts/SFNS.ttf",
        "C:\\Windows\\Fonts\\segoeui.ttf",
        NULL,
    };
    static const char *const sans_bold[] = {
        "/usr/share/fonts/liberation/LiberationSans-Bold.ttf",
        "/usr/share/fonts/droid/DroidSans-Bold.ttf",
        "/usr/share/fonts/truetype/dejavu/DejaVuSans-Bold.ttf",
        "/usr/share/fonts/Adwaita/AdwaitaSans-Regular.ttf",
        "C:\\Windows\\Fonts\\segoeuib.ttf",
        NULL,
    };
    static const char *const sans_italic[] = {
        "/usr/share/fonts/Adwaita/AdwaitaSans-Italic.ttf",
        "/usr/share/fonts/liberation/LiberationSans-Italic.ttf",
        NULL,
    };
    static const char *const mono_reg[] = {
        "/usr/share/fonts/TTF/JetBrainsMonoNerdFontMono-Regular.ttf",
        "/usr/share/fonts/TTF/FiraCodeMono-Regular.ttf",
        "/usr/share/fonts/TTF/FiraCode-Regular.ttf",
        "/usr/share/fonts/Adwaita/AdwaitaMono-Regular.ttf",
        "/usr/share/fonts/liberation/LiberationMono-Regular.ttf",
        "/usr/share/fonts/truetype/dejavu/DejaVuSansMono.ttf",
        "/System/Library/Fonts/Menlo.ttc",
        "C:\\Windows\\Fonts\\consola.ttf",
        NULL,
    };
    static const char *const mono_bold[] = {
        "/usr/share/fonts/TTF/JetBrainsMonoNerdFontMono-Bold.ttf",
        "/usr/share/fonts/TTF/FiraCode-Bold.ttf",
        "/usr/share/fonts/Adwaita/AdwaitaMono-Bold.ttf",
        "/usr/share/fonts/liberation/LiberationMono-Bold.ttf",
        "C:\\Windows\\Fonts\\consolab.ttf",
        NULL,
    };

    memset(host->font_paths, 0, sizeof(host->font_paths));
    pick_first_existing("HARNESS_FONT_SANS", sans_reg,
                        host->font_paths[HARNESS_FONT_ID(HARNESS_FONT_ROLE_SANS, HARNESS_FONT_WEIGHT_NORMAL)], 512);
    pick_first_existing(NULL, sans_bold,
                        host->font_paths[HARNESS_FONT_ID(HARNESS_FONT_ROLE_SANS, HARNESS_FONT_WEIGHT_BOLD)], 512);
    pick_first_existing(NULL, sans_italic,
                        host->font_paths[HARNESS_FONT_ID(HARNESS_FONT_ROLE_SANS, HARNESS_FONT_WEIGHT_ITALIC)], 512);

    pick_first_existing("HARNESS_FONT_MONO", mono_reg,
                        host->font_paths[HARNESS_FONT_ID(HARNESS_FONT_ROLE_MONO, HARNESS_FONT_WEIGHT_NORMAL)], 512);
    pick_first_existing(NULL, mono_bold,
                        host->font_paths[HARNESS_FONT_ID(HARNESS_FONT_ROLE_MONO, HARNESS_FONT_WEIGHT_BOLD)], 512);

    const char *disp = SDL_getenv("HARNESS_FONT_DISPLAY");
    if (disp && file_exists(disp)) {
        snprintf(host->font_paths[HARNESS_FONT_ID(HARNESS_FONT_ROLE_DISPLAY, HARNESS_FONT_WEIGHT_NORMAL)], 512, "%s", disp);
        snprintf(host->font_paths[HARNESS_FONT_ID(HARNESS_FONT_ROLE_DISPLAY, HARNESS_FONT_WEIGHT_BOLD)], 512, "%s", disp);
    } else {
        snprintf(host->font_paths[HARNESS_FONT_ID(HARNESS_FONT_ROLE_DISPLAY, HARNESS_FONT_WEIGHT_NORMAL)], 512, "%s",
                 host->font_paths[HARNESS_FONT_ID(HARNESS_FONT_ROLE_SANS, HARNESS_FONT_WEIGHT_NORMAL)]);
        snprintf(host->font_paths[HARNESS_FONT_ID(HARNESS_FONT_ROLE_DISPLAY, HARNESS_FONT_WEIGHT_BOLD)], 512, "%s",
                 host->font_paths[HARNESS_FONT_ID(HARNESS_FONT_ROLE_SANS, HARNESS_FONT_WEIGHT_BOLD)]);
    }
    host->font_gen++;
}

static void maybe_set_slot(HarnessUIHost *host, int slot, const char *spec, bool *all_ok) {
    if (!spec || !*spec) {
        return;
    }
    char resolved[512];
    if (resolve_font_candidate(host->home_dir, spec, resolved, sizeof(resolved))) {
        snprintf(host->font_paths[slot], sizeof(host->font_paths[slot]), "%s", resolved);
    } else if (all_ok) {
        *all_ok = false;
    }
}

bool harness_ui_apply_font_spec(HarnessUIHost *host, const HarnessFontSpec *spec) {
    if (!host || !spec) {
        return false;
    }
    harness_ui_init_default_fonts(host);
    bool all_ok = true;
    maybe_set_slot(host, HARNESS_FONT_ID(HARNESS_FONT_ROLE_SANS, HARNESS_FONT_WEIGHT_NORMAL), spec->sans, &all_ok);
    maybe_set_slot(host, HARNESS_FONT_ID(HARNESS_FONT_ROLE_SANS, HARNESS_FONT_WEIGHT_BOLD), spec->sans_bold, &all_ok);
    maybe_set_slot(host, HARNESS_FONT_ID(HARNESS_FONT_ROLE_SANS, HARNESS_FONT_WEIGHT_ITALIC), spec->sans_italic, &all_ok);
    maybe_set_slot(host, HARNESS_FONT_ID(HARNESS_FONT_ROLE_MONO, HARNESS_FONT_WEIGHT_NORMAL), spec->mono, &all_ok);
    maybe_set_slot(host, HARNESS_FONT_ID(HARNESS_FONT_ROLE_MONO, HARNESS_FONT_WEIGHT_BOLD), spec->mono_bold, &all_ok);
    maybe_set_slot(host, HARNESS_FONT_ID(HARNESS_FONT_ROLE_DISPLAY, HARNESS_FONT_WEIGHT_NORMAL), spec->display, &all_ok);
    maybe_set_slot(host, HARNESS_FONT_ID(HARNESS_FONT_ROLE_DISPLAY, HARNESS_FONT_WEIGHT_BOLD), spec->display_bold, &all_ok);
    host->font_gen++;
    return all_ok;
}

static void clear_text_cache_entry(TextCacheEntry *e) {
    if (e->text) {
        TTF_DestroyText(e->text);
        e->text = NULL;
    }
    free(e->copy);
    e->copy = NULL;
    e->len = 0;
    e->hash = 0;
}

void harness_ui_render_shutdown(void) {
    for (int i = 0; i < TEXT_CACHE_CAP; i++) {
        clear_text_cache_entry(&g_text_cache[i]);
    }
    for (int i = 0; i < FONT_CACHE_CAP; i++) {
        if (g_font_cache[i].font) {
            TTF_CloseFont(g_font_cache[i].font);
            g_font_cache[i].font = NULL;
        }
    }
}

static TTF_Font *get_font(HarnessUIHost *host, uint16_t font_id, uint16_t font_size) {
    if (!host) {
        return NULL;
    }
    uint16_t size = font_size > 0 ? font_size : 15;
    int role = HARNESS_FONT_ROLE_OF(font_id);
    int weight = HARNESS_FONT_WEIGHT_OF(font_id);
    if (role > HARNESS_FONT_ROLE_DISPLAY) {
        role = HARNESS_FONT_ROLE_SANS;
    }
    int slot = HARNESS_FONT_ID(role, weight);
    const char *path = host->font_paths[slot];
    TTF_FontStyleFlags synth_style = TTF_STYLE_NORMAL;

    if (!path[0]) {
        int base_slot = HARNESS_FONT_ID(role, HARNESS_FONT_WEIGHT_NORMAL);
        if (host->font_paths[base_slot][0]) {
            path = host->font_paths[base_slot];
            slot = base_slot;
            if (weight & HARNESS_FONT_WEIGHT_BOLD) {
                synth_style |= TTF_STYLE_BOLD;
            }
            if (weight & HARNESS_FONT_WEIGHT_ITALIC) {
                synth_style |= TTF_STYLE_ITALIC;
            }
        } else {
            slot = HARNESS_FONT_ID(HARNESS_FONT_ROLE_SANS, HARNESS_FONT_WEIGHT_NORMAL);
            path = host->font_paths[slot];
        }
    }
    if (!path[0]) {
        return NULL;
    }

    int cache_key = (slot << 2) | (synth_style & 3);
    g_font_tick++;
    int free_idx = -1;
    int lru_idx = 0;
    for (int i = 0; i < FONT_CACHE_CAP; i++) {
        FontCacheEntry *e = &g_font_cache[i];
        if (e->font && e->gen == host->font_gen && e->slot == cache_key && e->size == size) {
            e->last_used = g_font_tick;
            return e->font;
        }
        if (!e->font && free_idx < 0) {
            free_idx = i;
        }
        if (e->last_used < g_font_cache[lru_idx].last_used) {
            lru_idx = i;
        }
    }

    int dst = free_idx >= 0 ? free_idx : lru_idx;
    if (g_font_cache[dst].font) {
        TTF_CloseFont(g_font_cache[dst].font);
        g_font_cache[dst].font = NULL;
    }

    TTF_Font *f = TTF_OpenFont(path, (float)size);
    if (!f) {
        return NULL;
    }
    if (synth_style != TTF_STYLE_NORMAL) {
        TTF_SetFontStyle(f, synth_style);
    }
    g_font_cache[dst].slot = cache_key;
    g_font_cache[dst].size = size;
    g_font_cache[dst].gen = host->font_gen;
    g_font_cache[dst].font = f;
    g_font_cache[dst].last_used = g_font_tick;
    return f;
}

/* ---------------------------------------------------------- text measure */

Clay_Dimensions harness_ui_measure_text(Clay_StringSlice text,
                                        Clay_TextElementConfig *config,
                                        void *userData) {
    Clay_Dimensions out = {0.0f, 0.0f};
    HarnessUIHost *host = (HarnessUIHost *)userData;
    if (!host || !config || !text.chars || text.length <= 0) {
        return out;
    }
    TTF_Font *font = get_font(host, config->fontId, config->fontSize);
    if (!font) {
        out.height = (float)(config->fontSize > 0 ? config->fontSize : 15);
        return out;
    }
    int width = 0;
    size_t measured = 0;
    if (TTF_MeasureString(font, text.chars, (size_t)text.length, 0, &width, &measured)) {
        out.width = (float)width;
        if (config->letterSpacing > 0 && text.length > 1) {
            out.width += (float)(text.length - 1) * (float)config->letterSpacing;
        }
    }
    out.height = (float)TTF_GetFontHeight(font);
    return out;
}

/* ------------------------------------------------------- geometry helpers */

static float clampf(float v, float lo, float hi) {
    return v < lo ? lo : (v > hi ? hi : v);
}

static SDL_FColor fcolor_from_clay(const Clay_Color *c) {
    return (SDL_FColor){
        clampf(c->r / 255.0f, 0.0f, 1.0f),
        clampf(c->g / 255.0f, 0.0f, 1.0f),
        clampf(c->b / 255.0f, 0.0f, 1.0f),
        clampf(c->a / 255.0f, 0.0f, 1.0f),
    };
}

static SDL_Color u8color_from_clay(const Clay_Color *c) {
    return (SDL_Color){
        (Uint8)clampf(c->r, 0.0f, 255.0f),
        (Uint8)clampf(c->g, 0.0f, 255.0f),
        (Uint8)clampf(c->b, 0.0f, 255.0f),
        (Uint8)clampf(c->a, 0.0f, 255.0f),
    };
}

typedef struct {
    float x;
    float y;
} Pt2;

static int build_rounded_perimeter(Pt2 *pts, int max_pts,
                                   float x, float y, float w, float h,
                                   float rTL, float rTR, float rBR, float rBL) {
    const float pi = 3.14159265358979323846f;
    float max_r = 0.5f * (w < h ? w : h);
    rTL = clampf(rTL, 0.0f, max_r);
    rTR = clampf(rTR, 0.0f, max_r);
    rBR = clampf(rBR, 0.0f, max_r);
    rBL = clampf(rBL, 0.0f, max_r);

    struct { float cx, cy, r, a0, a1; } corners[4] = {
        {x + rTL,     y + rTL,     rTL, pi,        1.5f * pi},
        {x + w - rTR, y + rTR,     rTR, 1.5f * pi, 2.0f * pi},
        {x + w - rBR, y + h - rBR, rBR, 0.0f,      0.5f * pi},
        {x + rBL,     y + h - rBL, rBL, 0.5f * pi, pi},
    };
    int n = 0;
    for (int c = 0; c < 4; c++) {
        if (corners[c].r <= 0.25f) {
            if (n < max_pts) {
                pts[n++] = (Pt2){corners[c].cx, corners[c].cy};
            }
        } else {
            float step = (corners[c].a1 - corners[c].a0) / (float)ARC_SEGS;
            for (int i = 0; i <= ARC_SEGS && n < max_pts; i++) {
                float a = corners[c].a0 + (float)i * step;
                pts[n++] = (Pt2){
                    corners[c].cx + cosf(a) * corners[c].r,
                    corners[c].cy + sinf(a) * corners[c].r
                };
            }
        }
    }
    return n;
}

static void fill_rounded_box(HarnessUIHost *host, float x, float y, float w, float h,
                             float rTL, float rTR, float rBR, float rBL,
                             Clay_Color color, bool aa_fringe) {
    if (w <= 0.0f || h <= 0.0f || color.a <= 0.0f) {
        return;
    }
    float max_r = 0.5f * (w < h ? w : h);
    rTL = clampf(rTL, 0.0f, max_r);
    rTR = clampf(rTR, 0.0f, max_r);
    rBR = clampf(rBR, 0.0f, max_r);
    rBL = clampf(rBL, 0.0f, max_r);

    if (rTL <= 0.25f && rTR <= 0.25f && rBR <= 0.25f && rBL <= 0.25f) {
        SDL_FRect r = {x, y, w, h};
        SDL_Color c = u8color_from_clay(&color);
        SDL_SetRenderDrawColor(host->renderer, c.r, c.g, c.b, c.a);
        SDL_RenderFillRect(host->renderer, &r);
        return;
    }

    Pt2 inner[RING_MAX_PTS];
    int n = build_rounded_perimeter(inner, RING_MAX_PTS, x, y, w, h, rTL, rTR, rBR, rBL);
    if (n < 3) {
        return;
    }

    SDL_FColor fc = fcolor_from_clay(&color);
    SDL_FColor fc_zero = {fc.r, fc.g, fc.b, 0.0f};
    float cx = x + w * 0.5f;
    float cy = y + h * 0.5f;

    SDL_Vertex verts[FILL_MAX_VERTS];
    int indices[FILL_MAX_INDICES];
    int vc = 0;
    int ic = 0;

    verts[vc++] = (SDL_Vertex){{cx, cy}, fc, {0.5f, 0.5f}};
    for (int i = 0; i < n; i++) {
        verts[vc++] = (SDL_Vertex){{inner[i].x, inner[i].y}, fc, {0, 0}};
    }
    for (int i = 1; i <= n; i++) {
        indices[ic++] = 0;
        indices[ic++] = i;
        indices[ic++] = (i == n) ? 1 : i + 1;
    }

    if (aa_fringe) {
        float pad = 0.75f;
        float orTL = (rTL > 0.25f) ? (rTL + pad) : 0.0f;
        float orTR = (rTR > 0.25f) ? (rTR + pad) : 0.0f;
        float orBR = (rBR > 0.25f) ? (rBR + pad) : 0.0f;
        float orBL = (rBL > 0.25f) ? (rBL + pad) : 0.0f;
        Pt2 outer[RING_MAX_PTS];
        int n_out = build_rounded_perimeter(outer, RING_MAX_PTS,
                                            x - pad, y - pad, w + pad * 2.0f, h + pad * 2.0f,
                                            orTL, orTR, orBR, orBL);
        if (n_out == n && vc + n_out <= FILL_MAX_VERTS && ic + n_out * 6 <= FILL_MAX_INDICES) {
            int out_base = vc;
            for (int i = 0; i < n_out; i++) {
                verts[vc++] = (SDL_Vertex){{outer[i].x, outer[i].y}, fc_zero, {0, 0}};
            }
            for (int i = 0; i < n; i++) {
                int i1 = 1 + i;
                int i2 = 1 + ((i + 1) % n);
                int o1 = out_base + i;
                int o2 = out_base + ((i + 1) % n);
                indices[ic++] = i1;
                indices[ic++] = o1;
                indices[ic++] = i2;
                indices[ic++] = i2;
                indices[ic++] = o1;
                indices[ic++] = o2;
            }
        }
    }

    SDL_RenderGeometry(host->renderer, NULL, verts, vc, indices, ic);
}

static void draw_rect(HarnessUIHost *host, const Clay_BoundingBox *box,
                      const Clay_RectangleRenderData *data, const HarnessBoxDecor *decor) {
    if (box->width <= 0.0f || box->height <= 0.0f) {
        return;
    }
    SDL_SetRenderDrawBlendMode(host->renderer, SDL_BLENDMODE_BLEND);

    float rTL = data->cornerRadius.topLeft;
    float rTR = data->cornerRadius.topRight;
    float rBR = data->cornerRadius.bottomRight;
    float rBL = data->cornerRadius.bottomLeft;

    if (decor && decor->has_shadow && decor->shadow_color.a > 0.0f && decor->shadow_size > 0.0f) {
        static const float mults[3] = {0.14f, 0.28f, 0.50f};
        static const float spread[3] = {1.0f, 0.62f, 0.30f};
        for (int s = 0; s < 3; s++) {
            float sp = decor->shadow_size * spread[s];
            Clay_Color sc = decor->shadow_color;
            sc.a *= mults[s];
            fill_rounded_box(host,
                             box->x - sp,
                             box->y + decor->shadow_offset_y - sp * 0.45f,
                             box->width + sp * 2.0f,
                             box->height + sp * 2.0f,
                             rTL + sp, rTR + sp, rBR + sp, rBL + sp,
                             sc, false);
        }
    }

    if (data->backgroundColor.a > 0.0f) {
        fill_rounded_box(host, box->x, box->y, box->width, box->height,
                         rTL, rTR, rBR, rBL, data->backgroundColor, true);
    }

    if (decor && decor->has_sheen && decor->sheen_color.a > 0.0f &&
        box->width > 4.0f && box->height > 6.0f) {
        float inset_l = rTL > 1.0f ? rTL : 1.0f;
        float inset_r = rTR > 1.0f ? rTR : 1.0f;
        float sx = box->x + inset_l;
        float sw = box->width - inset_l - inset_r;
        if (sw > 1.0f) {
            SDL_FRect sheen_rect = {sx, box->y + 1.0f, sw, 1.0f};
            SDL_Color sc = u8color_from_clay(&decor->sheen_color);
            SDL_SetRenderDrawColor(host->renderer, sc.r, sc.g, sc.b, sc.a);
            SDL_RenderFillRect(host->renderer, &sheen_rect);
        }
    }
}

static void draw_border(HarnessUIHost *host, Clay_RenderCommand *cmd) {
    Clay_BorderRenderData *d = &cmd->renderData.border;
    Clay_BoundingBox b = cmd->boundingBox;
    if (b.width <= 0.0f || b.height <= 0.0f || d->color.a <= 0.0f) {
        return;
    }
    SDL_SetRenderDrawBlendMode(host->renderer, SDL_BLENDMODE_BLEND);

    bool uniform = (d->width.left == d->width.right &&
                    d->width.left == d->width.top &&
                    d->width.left == d->width.bottom &&
                    d->width.left > 0);
    float max_r = 0.5f * (b.width < b.height ? b.width : b.height);
    float rTL = clampf(d->cornerRadius.topLeft, 0.0f, max_r);
    float rTR = clampf(d->cornerRadius.topRight, 0.0f, max_r);
    float rBR = clampf(d->cornerRadius.bottomRight, 0.0f, max_r);
    float rBL = clampf(d->cornerRadius.bottomLeft, 0.0f, max_r);

    if (uniform && (rTL > 0.25f || rTR > 0.25f || rBR > 0.25f || rBL > 0.25f)) {
        float bw = (float)d->width.left;
        Pt2 outer[RING_MAX_PTS];
        Pt2 inner[RING_MAX_PTS];
        int n_out = build_rounded_perimeter(outer, RING_MAX_PTS, b.x, b.y, b.width, b.height,
                                            rTL, rTR, rBR, rBL);
        int n_in = build_rounded_perimeter(inner, RING_MAX_PTS,
                                           b.x + bw, b.y + bw,
                                           b.width - bw * 2.0f, b.height - bw * 2.0f,
                                           fmaxf(0.0f, rTL - bw), fmaxf(0.0f, rTR - bw),
                                           fmaxf(0.0f, rBR - bw), fmaxf(0.0f, rBL - bw));
        if (n_out >= 3 && n_out == n_in) {
            SDL_FColor fc = fcolor_from_clay(&d->color);
            SDL_Vertex verts[BORDER_MAX_VERTS];
            int indices[BORDER_MAX_INDICES];
            int vc = 0;
            int ic = 0;
            for (int i = 0; i < n_out && vc + 2 <= BORDER_MAX_VERTS; i++) {
                verts[vc++] = (SDL_Vertex){{outer[i].x, outer[i].y}, fc, {0, 0}};
                verts[vc++] = (SDL_Vertex){{inner[i].x, inner[i].y}, fc, {0, 0}};
            }
            for (int i = 0; i < n_out && ic + 6 <= BORDER_MAX_INDICES; i++) {
                int j = (i + 1) % n_out;
                int o0 = i * 2;
                int i0 = i * 2 + 1;
                int o1 = j * 2;
                int i1 = j * 2 + 1;
                indices[ic++] = o0;
                indices[ic++] = i0;
                indices[ic++] = o1;
                indices[ic++] = o1;
                indices[ic++] = i0;
                indices[ic++] = i1;
            }
            SDL_RenderGeometry(host->renderer, NULL, verts, vc, indices, ic);
            return;
        }
    }

    SDL_Color u8c = u8color_from_clay(&d->color);
    SDL_SetRenderDrawColor(host->renderer, u8c.r, u8c.g, u8c.b, u8c.a);
    if (d->width.top > 0) {
        SDL_FRect r = {b.x, b.y, b.width, (float)d->width.top};
        SDL_RenderFillRect(host->renderer, &r);
    }
    if (d->width.bottom > 0) {
        SDL_FRect r = {b.x, b.y + b.height - (float)d->width.bottom, b.width, (float)d->width.bottom};
        SDL_RenderFillRect(host->renderer, &r);
    }
    if (d->width.left > 0) {
        float top_in = (float)d->width.top;
        float bot_in = (float)d->width.bottom;
        if (b.height > top_in + bot_in) {
            SDL_FRect r = {b.x, b.y + top_in, (float)d->width.left, b.height - top_in - bot_in};
            SDL_RenderFillRect(host->renderer, &r);
        }
    }
    if (d->width.right > 0) {
        float top_in = (float)d->width.top;
        float bot_in = (float)d->width.bottom;
        if (b.height > top_in + bot_in) {
            SDL_FRect r = {b.x + b.width - (float)d->width.right, b.y + top_in,
                           (float)d->width.right, b.height - top_in - bot_in};
            SDL_RenderFillRect(host->renderer, &r);
        }
    }
}

/* ----------------------------------------------------------- cached text */

static uint64_t hash_text_key(uint32_t gen, uint16_t fid, uint16_t fsz,
                              const char *s, size_t len) {
    uint64_t h = 14695981039346656037ULL;
    h ^= gen; h *= 1099511628211ULL;
    h ^= fid; h *= 1099511628211ULL;
    h ^= fsz; h *= 1099511628211ULL;
    for (size_t i = 0; i < len; i++) {
        h ^= (unsigned char)s[i];
        h *= 1099511628211ULL;
    }
    return h ? h : 1;
}

static TTF_Text *get_cached_text(HarnessUIHost *host, uint16_t font_id, uint16_t font_size,
                                 const char *chars, size_t len) {
    uint64_t h = hash_text_key(host->font_gen, font_id, font_size, chars, len);
    int free_idx = -1;
    int lru_idx = 0;

    for (int i = 0; i < TEXT_CACHE_CAP; i++) {
        TextCacheEntry *e = &g_text_cache[i];
        if (e->text && e->hash == h && e->gen == host->font_gen &&
            e->font_id == font_id && e->font_size == font_size &&
            e->len == len && e->copy && memcmp(e->copy, chars, len) == 0) {
            e->last_frame = g_frame_tick;
            return e->text;
        }
        if (!e->text && free_idx < 0) {
            free_idx = i;
        }
        if (e->last_frame < g_text_cache[lru_idx].last_frame) {
            lru_idx = i;
        }
    }

    TTF_Font *font = get_font(host, font_id, font_size);
    if (!font) {
        return NULL;
    }
    TTF_Text *t = TTF_CreateText(host->text_engine, font, chars, len);
    if (!t) {
        return NULL;
    }

    int dst = free_idx >= 0 ? free_idx : lru_idx;
    clear_text_cache_entry(&g_text_cache[dst]);
    char *copy = (char *)malloc(len + 1);
    if (!copy) {
        TTF_DestroyText(t);
        return NULL;
    }
    memcpy(copy, chars, len);
    copy[len] = '\0';

    g_text_cache[dst].hash = h;
    g_text_cache[dst].gen = host->font_gen;
    g_text_cache[dst].font_id = font_id;
    g_text_cache[dst].font_size = font_size;
    g_text_cache[dst].len = len;
    g_text_cache[dst].copy = copy;
    g_text_cache[dst].text = t;
    g_text_cache[dst].last_frame = g_frame_tick;
    return t;
}

static void draw_text(HarnessUIHost *host, Clay_RenderCommand *cmd) {
    Clay_TextRenderData *data = &cmd->renderData.text;
    if (!host->text_engine || !data->stringContents.chars || data->stringContents.length <= 0) {
        return;
    }
    TTF_Text *text = get_cached_text(host, data->fontId, data->fontSize,
                                     data->stringContents.chars,
                                     (size_t)data->stringContents.length);
    if (!text) {
        return;
    }
    SDL_Color c = u8color_from_clay(&data->textColor);
    TTF_SetTextColor(text, c.r, c.g, c.b, c.a);
    TTF_DrawRendererText(text, cmd->boundingBox.x, cmd->boundingBox.y);
}

void harness_ui_render(HarnessUIHost *host, Clay_RenderCommandArray *commands) {
    if (!host || !host->renderer || !commands) {
        return;
    }
    g_frame_tick++;
    SDL_Rect clip_stack[CLIP_STACK_CAP];
    int clip_depth = 0;

    for (int32_t i = 0; i < commands->length; i++) {
        Clay_RenderCommand *cmd = Clay_RenderCommandArray_Get(commands, i);
        if (!cmd) {
            continue;
        }
        switch (cmd->commandType) {
        case CLAY_RENDER_COMMAND_TYPE_RECTANGLE:
            draw_rect(host, &cmd->boundingBox, &cmd->renderData.rectangle,
                      (const HarnessBoxDecor *)cmd->userData);
            break;
        case CLAY_RENDER_COMMAND_TYPE_BORDER:
            draw_border(host, cmd);
            break;
        case CLAY_RENDER_COMMAND_TYPE_TEXT:
            draw_text(host, cmd);
            break;
        case CLAY_RENDER_COMMAND_TYPE_SCISSOR_START: {
            Clay_BoundingBox b = cmd->boundingBox;
            SDL_Rect next = {
                (int)floorf(b.x), (int)floorf(b.y),
                (int)ceilf(b.width), (int)ceilf(b.height)
            };
            if (next.w < 0) next.w = 0;
            if (next.h < 0) next.h = 0;
            if (clip_depth > 0) {
                SDL_Rect clipped;
                if (!SDL_GetRectIntersection(&clip_stack[clip_depth - 1], &next, &clipped)) {
                    clipped = (SDL_Rect){next.x, next.y, 0, 0};
                }
                next = clipped;
            }
            if (clip_depth < CLIP_STACK_CAP) {
                clip_stack[clip_depth++] = next;
            }
            SDL_SetRenderClipRect(host->renderer, &next);
            break;
        }
        case CLAY_RENDER_COMMAND_TYPE_SCISSOR_END:
            if (clip_depth > 0) {
                clip_depth--;
            }
            SDL_SetRenderClipRect(host->renderer, clip_depth > 0 ? &clip_stack[clip_depth - 1] : NULL);
            break;
        default:
            break;
        }
    }
    SDL_SetRenderClipRect(host->renderer, NULL);

    /* Evict stale text entries after 120 unused frames or on font reload. */
    if ((g_frame_tick % 60) == 0) {
        for (int i = 0; i < TEXT_CACHE_CAP; i++) {
            TextCacheEntry *e = &g_text_cache[i];
            if (e->text && (e->gen != host->font_gen || (g_frame_tick - e->last_frame) > 120)) {
                clear_text_cache_entry(e);
            }
        }
    }
}
