/*
 * C99 <-> Lua bridge implementing ui/include/lua_api.h.
 *
 * Only the modules declared in lua_api.h are exposed. All Lua callbacks run
 * on the main thread and are wrapped in pcall so a bad Lua script can never
 * take down the host or leave Clay elements unbalanced.
 */
#include "ui_host.h"
#include "render.h"
#include "clay.h"

#include <math.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

#ifdef _WIN32
#include <windows.h>
#else
#include <dirent.h>
#endif

/* LuaJIT exposes the 5.1 length API under a different name. */
#if defined(LUA_VERSION_NUM) && LUA_VERSION_NUM < 502
#define lua_rawlen(L, idx) lua_objlen((L), (idx))
#endif

#define MAX_SCROLL_STATES 32

typedef struct {
    uint32_t id;
    float last_max_y;
    bool sticky;
    bool used;
} ScrollState;

static HarnessUIHost *g_host = NULL;
static const HarnessHostVTable *g_vt = NULL;

static int g_click_ref = LUA_NOREF;      /* id -> function (per-frame) */
static int g_input_ref = LUA_NOREF;      /* id -> true (per-frame) */
static int g_ipc_ref = LUA_NOREF;        /* event -> {function,...} */
static int g_inputs_ref = LUA_NOREF;     /* id -> {value,on_change,on_submit,__render_tmp} */
static int g_theme_ref = LUA_NOREF;      /* current theme table */

static ScrollState g_scrolls[MAX_SCROLL_STATES];
static char g_density[32] = "comfortable";
static char g_focused[128] = "";

#define FRAME_CHUNK_DEFAULT (512u * 1024u)

typedef struct FrameChunk {
    struct FrameChunk *next;
    size_t cap;
    size_t used;
    double align_pad;
    char data[];
} FrameChunk;

static FrameChunk *g_arena_head = NULL;
static FrameChunk *g_arena_cur = NULL;
static bool g_arena_atexit = false;

static void arena_free_all(void) {
    FrameChunk *c = g_arena_head;
    while (c) {
        FrameChunk *next = c->next;
        free(c);
        c = next;
    }
    g_arena_head = NULL;
    g_arena_cur = NULL;
}

static void arena_reset(void) {
    for (FrameChunk *c = g_arena_head; c; c = c->next) {
        c->used = 0;
    }
    g_arena_cur = g_arena_head;
}

static void *arena_alloc(size_t size, size_t align) {
    if (align < 1) {
        align = 1;
    }
    size_t need = size + align;
    FrameChunk *c = g_arena_cur;
    while (c) {
        size_t off = (c->used + align - 1) & ~(align - 1);
        if (off + size <= c->cap) {
            c->used = off + size;
            g_arena_cur = c;
            return c->data + off;
        }
        c = c->next;
    }
    size_t cap = FRAME_CHUNK_DEFAULT;
    if (need > cap) {
        cap = need;
    }
    FrameChunk *nc = (FrameChunk *)malloc(sizeof(FrameChunk) + cap);
    if (!nc) {
        return NULL;
    }
    nc->next = NULL;
    nc->cap = cap;
    nc->used = size;
    if (!g_arena_head) {
        g_arena_head = nc;
        if (!g_arena_atexit) {
            g_arena_atexit = true;
            atexit(arena_free_all);
        }
    } else {
        FrameChunk *tail = g_arena_head;
        while (tail->next) {
            tail = tail->next;
        }
        tail->next = nc;
    }
    g_arena_cur = nc;
    return nc->data;
}

static Clay_String arena_clay_lstring(const char *s, size_t len) {
    Clay_String out;
    out.isStaticallyAllocated = false;
    if (!s || len == 0) {
        out.length = 0;
        out.chars = "";
        return out;
    }
    char *copy = (char *)arena_alloc(len + 1, 1);
    if (!copy) {
        out.length = 0;
        out.chars = "";
        return out;
    }
    memcpy(copy, s, len);
    copy[len] = '\0';
    out.length = (int32_t)len;
    out.chars = copy;
    return out;
}

static Clay_String arena_clay_string(const char *s) {
    return arena_clay_lstring(s, s ? strlen(s) : 0);
}

/* ------------------------------------------------------------------ utils */

static void report_lua_error(lua_State *L, const char *where) {
    const char *msg = lua_tostring(L, -1);
    char buf[1024];
    snprintf(buf, sizeof(buf), "%s: %s", where, msg ? msg : "unknown error");
    if (g_vt && g_vt->log_msg && g_host) {
        g_vt->log_msg(g_host, "error", buf);
    } else {
        harness_host_log("error", buf);
    }
}

static Clay_String clay_string(const char *s) {
    Clay_String out;
    out.isStaticallyAllocated = false;
    out.length = s ? (int32_t)strlen(s) : 0;
    out.chars = s ? s : "";
    return out;
}

static Clay_Color parse_color_string(const char *s, Clay_Color fallback) {
    if (!s) {
        return fallback;
    }
    if (*s == '#') {
        s++;
    }
    unsigned int r = 0, g = 0, b = 0, a = 255;
    size_t n = strlen(s);
    if (n == 6 && sscanf(s, "%2x%2x%2x", &r, &g, &b) == 3) {
        return (Clay_Color){(float)r, (float)g, (float)b, 255.0f};
    }
    if (n == 8 && sscanf(s, "%2x%2x%2x%2x", &r, &g, &b, &a) == 4) {
        return (Clay_Color){(float)r, (float)g, (float)b, (float)a};
    }
    return fallback;
}

static Clay_Color opt_color(lua_State *L, int idx, const char *key, Clay_Color fallback) {
    lua_getfield(L, idx, key);
    const char *s = lua_tostring(L, -1);
    Clay_Color out = parse_color_string(s, fallback);
    lua_pop(L, 1);
    return out;
}

static Clay_SizingAxis make_sizing(lua_State *L, int idx, const char *key) {
    Clay_SizingAxis axis;
    memset(&axis, 0, sizeof(axis));
    axis.type = CLAY__SIZING_TYPE_FIT;
    lua_getfield(L, idx, key);
    if (lua_type(L, -1) == LUA_TNUMBER) {
        float v = (float)lua_tonumber(L, -1);
        axis.size.minMax.min = v;
        axis.size.minMax.max = v;
        axis.type = CLAY__SIZING_TYPE_FIXED;
    } else if (lua_type(L, -1) == LUA_TSTRING) {
        const char *s = lua_tostring(L, -1);
        if (strcmp(s, "grow") == 0) {
            axis.type = CLAY__SIZING_TYPE_GROW;
        } else if (strcmp(s, "percent") == 0) {
            axis.type = CLAY__SIZING_TYPE_PERCENT;
        }
    }
    lua_pop(L, 1);
    return axis;
}

static uint16_t opt_u16_field(lua_State *L, int tbl_idx, const char *key, uint16_t def) {
    lua_getfield(L, tbl_idx, key);
    uint16_t out = lua_isnumber(L, -1) ? (uint16_t)lua_tointeger(L, -1) : def;
    lua_pop(L, 1);
    return out;
}

static float opt_f32_field(lua_State *L, int tbl_idx, const char *key, float def) {
    lua_getfield(L, tbl_idx, key);
    float out = lua_isnumber(L, -1) ? (float)lua_tonumber(L, -1) : def;
    lua_pop(L, 1);
    return out;
}

static Clay_Padding make_padding(lua_State *L, int idx) {
    Clay_Padding p = {0, 0, 0, 0};
    lua_getfield(L, idx, "padding");
    if (lua_isnumber(L, -1)) {
        uint16_t v = (uint16_t)lua_tointeger(L, -1);
        p.left = p.right = p.top = p.bottom = v;
    } else if (lua_istable(L, -1)) {
        int t = lua_gettop(L);
        p.left = opt_u16_field(L, t, "l", 0);
        p.right = opt_u16_field(L, t, "r", 0);
        p.top = opt_u16_field(L, t, "t", 0);
        p.bottom = opt_u16_field(L, t, "b", 0);
    }
    lua_pop(L, 1);
    return p;
}

static Clay_CornerRadius make_radius(lua_State *L, int idx) {
    Clay_CornerRadius r = {0, 0, 0, 0};
    lua_getfield(L, idx, "radius");
    if (lua_isnumber(L, -1)) {
        float v = (float)lua_tonumber(L, -1);
        if (v > 0) {
            r.topLeft = r.topRight = r.bottomLeft = r.bottomRight = v;
        }
    } else if (lua_istable(L, -1)) {
        int t = lua_gettop(L);
        r.topLeft = opt_f32_field(L, t, "tl", 0.0f);
        r.topRight = opt_f32_field(L, t, "tr", 0.0f);
        r.bottomLeft = opt_f32_field(L, t, "bl", 0.0f);
        r.bottomRight = opt_f32_field(L, t, "br", 0.0f);
    }
    lua_pop(L, 1);
    return r;
}

static void parse_border_table(lua_State *L, int border_idx, Clay_BorderElementConfig *out) {
    if (!lua_istable(L, border_idx)) {
        return;
    }
    out->color = opt_color(L, border_idx, "color", (Clay_Color){42, 46, 53, 255});
    lua_getfield(L, border_idx, "width");
    if (lua_isnumber(L, -1)) {
        uint16_t w = (uint16_t)lua_tointeger(L, -1);
        out->width.left = out->width.right = out->width.top = out->width.bottom = w;
    } else if (lua_istable(L, -1)) {
        int wt = lua_gettop(L);
        out->width.left = opt_u16_field(L, wt, "l", 0);
        out->width.right = opt_u16_field(L, wt, "r", 0);
        out->width.top = opt_u16_field(L, wt, "t", 0);
        out->width.bottom = opt_u16_field(L, wt, "b", 0);
    }
    lua_pop(L, 1);
}

static bool get_element_id(lua_State *L, int idx, Clay_ElementId *out) {
    lua_getfield(L, idx, "id");
    if (lua_type(L, -1) == LUA_TSTRING) {
        size_t len = 0;
        const char *s = lua_tolstring(L, -1, &len);
        Clay_String cs = arena_clay_lstring(s, len);
        *out = Clay_GetElementId(cs);
        lua_pop(L, 1);
        return true;
    }
    lua_pop(L, 1);
    return false;
}

static void apply_box_options(lua_State *L, int idx, Clay_ElementDeclaration *decl) {
    memset(decl, 0, sizeof(*decl));
    decl->layout.sizing.width = make_sizing(L, idx, "width");
    decl->layout.sizing.height = make_sizing(L, idx, "height");
    decl->layout.padding = make_padding(L, idx);
    decl->backgroundColor = opt_color(L, idx, "bg", (Clay_Color){0, 0, 0, 0});

    lua_getfield(L, idx, "gap");
    decl->layout.childGap = (uint16_t)lua_tointeger(L, -1);
    lua_pop(L, 1);

    lua_getfield(L, idx, "dir");
    const char *dir = lua_tostring(L, -1);
    decl->layout.layoutDirection = (dir && strcmp(dir, "row") == 0)
                                       ? CLAY_LEFT_TO_RIGHT
                                       : CLAY_TOP_TO_BOTTOM;
    lua_pop(L, 1);

    lua_getfield(L, idx, "align_x");
    const char *ax = lua_tostring(L, -1);
    if (ax && strcmp(ax, "center") == 0) {
        decl->layout.childAlignment.x = CLAY_ALIGN_X_CENTER;
    } else if (ax && strcmp(ax, "right") == 0) {
        decl->layout.childAlignment.x = CLAY_ALIGN_X_RIGHT;
    }
    lua_pop(L, 1);

    lua_getfield(L, idx, "align_y");
    const char *ay = lua_tostring(L, -1);
    if (ay && strcmp(ay, "center") == 0) {
        decl->layout.childAlignment.y = CLAY_ALIGN_Y_CENTER;
    } else if (ay && strcmp(ay, "bottom") == 0) {
        decl->layout.childAlignment.y = CLAY_ALIGN_Y_BOTTOM;
    }
    lua_pop(L, 1);

    decl->cornerRadius = make_radius(L, idx);

    lua_getfield(L, idx, "border");
    parse_border_table(L, lua_gettop(L), &decl->border);
    lua_pop(L, 1);

    lua_getfield(L, idx, "clip");
    if (lua_toboolean(L, -1)) {
        decl->clip.horizontal = true;
        decl->clip.vertical = true;
    }
    lua_pop(L, 1);

    lua_getfield(L, idx, "floating");
    bool is_floating = lua_toboolean(L, -1) != 0;
    lua_pop(L, 1);
    if (is_floating) {
        decl->floating.attachTo = CLAY_ATTACH_TO_ROOT;
        lua_getfield(L, idx, "attach");
        const char *att = lua_tostring(L, -1);
        if (att && strcmp(att, "parent") == 0) {
            decl->floating.attachTo = CLAY_ATTACH_TO_PARENT;
        }
        lua_pop(L, 1);

        lua_getfield(L, idx, "z_index");
        decl->floating.zIndex = lua_isnumber(L, -1) ? (int16_t)lua_tointeger(L, -1) : 100;
        lua_pop(L, 1);

        lua_getfield(L, idx, "offset");
        if (lua_istable(L, -1)) {
            int ot = lua_gettop(L);
            decl->floating.offset.x = opt_f32_field(L, ot, "x", 0.0f);
            decl->floating.offset.y = opt_f32_field(L, ot, "y", 0.0f);
        }
        lua_pop(L, 1);
    }

    HarnessBoxDecor decor;
    memset(&decor, 0, sizeof(decor));
    bool has_decor = false;

    lua_getfield(L, idx, "sheen");
    if (lua_type(L, -1) == LUA_TSTRING) {
        decor.has_sheen = true;
        decor.sheen_color = parse_color_string(lua_tostring(L, -1), (Clay_Color){255, 255, 255, 16});
        has_decor = true;
    }
    lua_pop(L, 1);

    lua_getfield(L, idx, "shadow");
    if (lua_istable(L, -1)) {
        int st = lua_gettop(L);
        decor.has_shadow = true;
        decor.shadow_color = opt_color(L, st, "color", (Clay_Color){0, 0, 0, 110});
        decor.shadow_size = opt_f32_field(L, st, "size", 16.0f);
        decor.shadow_offset_y = opt_f32_field(L, st, "offset_y", 6.0f);
        has_decor = true;
    }
    lua_pop(L, 1);

    if (has_decor) {
        HarnessBoxDecor *copy = (HarnessBoxDecor *)arena_alloc(sizeof(HarnessBoxDecor), sizeof(void *));
        if (copy) {
            *copy = decor;
            decl->userData = copy;
        }
    }
}

static void call_children(lua_State *L, int index) {
    if (lua_type(L, index) != LUA_TFUNCTION) {
        return;
    }
    lua_pushvalue(L, index);
    if (lua_pcall(L, 0, 0, 0) != 0) {
        report_lua_error(L, "children function");
        lua_pop(L, 1);
    }
}

static void parse_text_config(lua_State *L, int opts_idx, Clay_TextElementConfig *config) {
    memset(config, 0, sizeof(*config));
    config->textColor = (Clay_Color){230, 233, 239, 255};
    config->fontSize = 15;
    config->lineHeight = 0;
    config->letterSpacing = 0;
    config->wrapMode = CLAY_TEXT_WRAP_WORDS;
    config->textAlignment = CLAY_TEXT_ALIGN_LEFT;

    uint16_t role = HARNESS_FONT_ROLE_SANS;
    uint16_t weight = HARNESS_FONT_WEIGHT_NORMAL;

    if (lua_istable(L, opts_idx)) {
        config->textColor = opt_color(L, opts_idx, "color", config->textColor);

        lua_getfield(L, opts_idx, "size");
        if (lua_isnumber(L, -1)) {
            int sz = (int)lua_tointeger(L, -1);
            config->fontSize = (uint16_t)(sz > 0 ? sz : 15);
        }
        lua_pop(L, 1);

        lua_getfield(L, opts_idx, "font");
        const char *font = lua_tostring(L, -1);
        if (font) {
            if (strcmp(font, "mono") == 0) {
                role = HARNESS_FONT_ROLE_MONO;
            } else if (strcmp(font, "display") == 0) {
                role = HARNESS_FONT_ROLE_DISPLAY;
            }
        }
        lua_pop(L, 1);

        lua_getfield(L, opts_idx, "weight");
        const char *wt = lua_tostring(L, -1);
        if (wt) {
            if (strcmp(wt, "bold") == 0) {
                weight = HARNESS_FONT_WEIGHT_BOLD;
            } else if (strcmp(wt, "italic") == 0) {
                weight = HARNESS_FONT_WEIGHT_ITALIC;
            } else if (strcmp(wt, "bold_italic") == 0) {
                weight = HARNESS_FONT_WEIGHT_BOLD_ITALIC;
            }
        }
        lua_pop(L, 1);

        lua_getfield(L, opts_idx, "line_height");
        if (lua_isnumber(L, -1)) {
            int lh = (int)lua_tointeger(L, -1);
            config->lineHeight = (uint16_t)(lh > 0 ? lh : 0);
        }
        lua_pop(L, 1);

        lua_getfield(L, opts_idx, "letter_spacing");
        if (lua_isnumber(L, -1)) {
            int ls = (int)lua_tointeger(L, -1);
            config->letterSpacing = (uint16_t)(ls > 0 ? ls : 0);
        }
        lua_pop(L, 1);

        lua_getfield(L, opts_idx, "wrap");
        const char *wrap = lua_tostring(L, -1);
        if (wrap && strcmp(wrap, "none") == 0) {
            config->wrapMode = CLAY_TEXT_WRAP_NONE;
        }
        lua_pop(L, 1);

        lua_getfield(L, opts_idx, "align");
        const char *align = lua_tostring(L, -1);
        if (align && strcmp(align, "center") == 0) {
            config->textAlignment = CLAY_TEXT_ALIGN_CENTER;
        } else if (align && strcmp(align, "right") == 0) {
            config->textAlignment = CLAY_TEXT_ALIGN_RIGHT;
        }
        lua_pop(L, 1);
    }

    config->fontId = HARNESS_FONT_ID(role, weight);
}

/* ---------------------------------------------------------------- ui module */

static int l_ui_box(lua_State *L) {
    int top = lua_gettop(L);
    luaL_checktype(L, 1, LUA_TTABLE);
    Clay_ElementId id;
    bool has_id = get_element_id(L, 1, &id);
    Clay_ElementDeclaration decl;
    apply_box_options(L, 1, &decl);

    if (has_id) {
        Clay__OpenElementWithId(id);
    } else {
        Clay__OpenElement();
    }
    Clay__ConfigureOpenElement(decl);
    call_children(L, 2);
    Clay__CloseElement();
    lua_settop(L, top);
    return 0;
}

static int l_ui_text(lua_State *L) {
    int top = lua_gettop(L);
    size_t len = 0;
    const char *text = luaL_checklstring(L, 1, &len);
    Clay_TextElementConfig config;
    parse_text_config(L, 2, &config);

    Clay_String cs = arena_clay_lstring(text, len);
    Clay__OpenTextElement(cs, config);
    lua_settop(L, top);
    return 0;
}

static int l_ui_measure_text(lua_State *L) {
    int top = lua_gettop(L);
    size_t len = 0;
    const char *text = luaL_checklstring(L, 1, &len);
    Clay_TextElementConfig config;
    parse_text_config(L, 2, &config);

    Clay_StringSlice slice = {(int32_t)len, text, text};
    Clay_Dimensions dims = harness_ui_measure_text(slice, &config, g_host);
    lua_settop(L, top);
    lua_newtable(L);
    lua_pushnumber(L, (lua_Number)dims.width);
    lua_setfield(L, -2, "width");
    lua_pushnumber(L, (lua_Number)dims.height);
    lua_setfield(L, -2, "height");
    return 1;
}

static ScrollState *find_scroll_state(uint32_t id) {
    int free_idx = -1;
    for (int i = 0; i < MAX_SCROLL_STATES; i++) {
        if (g_scrolls[i].used && g_scrolls[i].id == id) {
            return &g_scrolls[i];
        }
        if (!g_scrolls[i].used && free_idx < 0) {
            free_idx = i;
        }
    }
    int slot = free_idx >= 0 ? free_idx : 0;
    g_scrolls[slot].id = id;
    g_scrolls[slot].last_max_y = 0.0f;
    g_scrolls[slot].sticky = true;
    g_scrolls[slot].used = true;
    return &g_scrolls[slot];
}

static int l_ui_scroll(lua_State *L) {
    int top = lua_gettop(L);
    luaL_checktype(L, 2, LUA_TTABLE);
    const char *id = luaL_checkstring(L, 1);
    Clay_ElementDeclaration decl;
    apply_box_options(L, 2, &decl);

    bool vertical = true, horizontal = false, auto_bottom = false;
    lua_getfield(L, 2, "vertical");
    if (!lua_isnil(L, -1)) {
        vertical = lua_toboolean(L, -1) != 0;
    }
    lua_pop(L, 1);
    lua_getfield(L, 2, "horizontal");
    horizontal = lua_toboolean(L, -1) != 0;
    lua_pop(L, 1);
    lua_getfield(L, 2, "auto_bottom");
    auto_bottom = lua_toboolean(L, -1) != 0;
    lua_pop(L, 1);

    Clay_Color thumb_color = (Clay_Color){136, 144, 158, 90};
    float thumb_w = 4.0f;
    lua_getfield(L, 2, "scrollbar");
    if (lua_istable(L, -1)) {
        int st = lua_gettop(L);
        thumb_color = opt_color(L, st, "thumb", thumb_color);
        thumb_w = opt_f32_field(L, st, "width", thumb_w);
    }
    lua_pop(L, 1);

    Clay_ElementId eid = Clay_GetElementId(arena_clay_string(id));
    Clay__OpenElementWithId(eid);
    Clay_ScrollContainerData sdata = Clay_GetScrollContainerData(eid);
    if (sdata.found && sdata.scrollPosition) {
        float view_h = sdata.scrollContainerDimensions.height;
        float content_h = sdata.contentDimensions.height;
        float max_y = content_h - view_h;
        if (max_y < 0.0f) {
            max_y = 0.0f;
        }
        if (auto_bottom) {
            ScrollState *st = find_scroll_state(eid.id);
            float cur_y = sdata.scrollPosition->y;
            if (max_y <= 1.0f || cur_y <= -max_y + 12.0f) {
                st->sticky = true;
            } else if (fabsf(max_y - st->last_max_y) < 1.0f && cur_y > -max_y + 24.0f) {
                st->sticky = false;
            }
            if (st->sticky) {
                sdata.scrollPosition->y = max_y > 0.0f ? -max_y : 0.0f;
            }
            st->last_max_y = max_y;
        } else {
            if (sdata.scrollPosition->y < -max_y) {
                sdata.scrollPosition->y = -max_y;
            }
            if (sdata.scrollPosition->y > 0.0f) {
                sdata.scrollPosition->y = 0.0f;
            }
        }
    }
    decl.clip.horizontal = horizontal;
    decl.clip.vertical = vertical;
    decl.clip.childOffset = Clay_GetScrollOffset();
    Clay__ConfigureOpenElement(decl);

    call_children(L, 3);

    sdata = Clay_GetScrollContainerData(eid);
    if (sdata.found && sdata.scrollPosition) {
        float view_h = sdata.scrollContainerDimensions.height;
        float content_h = sdata.contentDimensions.height;
        float max_y = content_h - view_h;
        if (max_y < 0.0f) {
            max_y = 0.0f;
        }
        if (vertical && max_y > 2.0f && view_h > 8.0f && thumb_w > 0.0f) {
            float ratio = view_h / content_h;
            float thumb_h = ratio * view_h;
            if (thumb_h < 24.0f) {
                thumb_h = 24.0f;
            }
            if (thumb_h > view_h) {
                thumb_h = view_h;
            }
            float frac = (-sdata.scrollPosition->y) / max_y;
            if (frac < 0.0f) frac = 0.0f;
            if (frac > 1.0f) frac = 1.0f;
            float thumb_y = frac * (view_h - thumb_h);

            Clay_ElementDeclaration bar;
            memset(&bar, 0, sizeof(bar));
            bar.layout.sizing.width = (Clay_SizingAxis){.size = {.minMax = {thumb_w, thumb_w}}, .type = CLAY__SIZING_TYPE_FIXED};
            bar.layout.sizing.height = (Clay_SizingAxis){.size = {.minMax = {thumb_h, thumb_h}}, .type = CLAY__SIZING_TYPE_FIXED};
            bar.backgroundColor = thumb_color;
            bar.cornerRadius = (Clay_CornerRadius){thumb_w * 0.5f, thumb_w * 0.5f, thumb_w * 0.5f, thumb_w * 0.5f};
            bar.floating.attachTo = CLAY_ATTACH_TO_PARENT;
            bar.floating.attachPoints.element = CLAY_ATTACH_POINT_RIGHT_TOP;
            bar.floating.attachPoints.parent = CLAY_ATTACH_POINT_RIGHT_TOP;
            bar.floating.offset.x = -3.0f;
            bar.floating.offset.y = thumb_y;
            bar.floating.zIndex = 2;
            bar.floating.pointerCaptureMode = CLAY_POINTER_CAPTURE_MODE_PASSTHROUGH;
            Clay__OpenElement();
            Clay__ConfigureOpenElement(bar);
            Clay__CloseElement();
        }
    }

    Clay__CloseElement();
    lua_settop(L, top);
    return 0;
}

static void register_input_target(lua_State *L, const char *id) {
    lua_rawgeti(L, LUA_REGISTRYINDEX, g_input_ref);
    lua_pushboolean(L, 1);
    lua_setfield(L, -2, id);
    lua_pop(L, 1);
}

static void ensure_input_entry(lua_State *L, const char *id) {
    /* stack: inputs table; leaves entry table on top */
    lua_getfield(L, -1, id);
    if (!lua_istable(L, -1)) {
        lua_pop(L, 1);
        lua_newtable(L);
        lua_pushvalue(L, -1);
        lua_setfield(L, -3, id);
    }
}

static int l_ui_input(lua_State *L) {
    int top = lua_gettop(L);
    const char *id = luaL_checkstring(L, 1);
    register_input_target(L, id);
    if (!lua_istable(L, 2)) {
        lua_newtable(L);
        lua_insert(L, 2);
    }

    lua_rawgeti(L, LUA_REGISTRYINDEX, g_inputs_ref);
    int inputs_idx = lua_gettop(L);
    ensure_input_entry(L, id);
    int entry_idx = lua_gettop(L);

    lua_getfield(L, 2, "value");
    if (lua_type(L, -1) != LUA_TSTRING) {
        lua_pop(L, 1);
        lua_getfield(L, entry_idx, "value");
        if (lua_type(L, -1) != LUA_TSTRING) {
            lua_pop(L, 1);
            lua_pushliteral(L, "");
        }
    }
    lua_pushvalue(L, -1);
    lua_setfield(L, entry_idx, "value");
    size_t value_len = 0;
    const char *value = lua_tolstring(L, -1, &value_len);

    lua_getfield(L, 2, "multiline");
    bool multiline = lua_toboolean(L, -1) != 0;
    lua_pop(L, 1);
    lua_pushboolean(L, multiline ? 1 : 0);
    lua_setfield(L, entry_idx, "multiline");

    const char *slot_names[] = {"on_change", "on_submit"};
    for (int i = 0; i < 2; i++) {
        lua_getfield(L, 2, slot_names[i]);
        if (lua_isfunction(L, -1)) {
            lua_pushvalue(L, -1);
            lua_setfield(L, entry_idx, slot_names[i]);
        }
        lua_pop(L, 1);
    }

    Clay_ElementDeclaration decl;
    apply_box_options(L, 2, &decl);
    decl.layout.layoutDirection = CLAY_LEFT_TO_RIGHT;
    decl.layout.sizing.height = make_sizing(L, 2, "height");
    if (decl.layout.sizing.height.type == CLAY__SIZING_TYPE_FIT) {
        decl.layout.sizing.height.size.minMax.min = 34;
        decl.layout.sizing.height.size.minMax.max = 34;
        decl.layout.sizing.height.type = CLAY__SIZING_TYPE_FIXED;
    }
    if (decl.backgroundColor.a == 0) {
        decl.backgroundColor = (Clay_Color){17, 19, 22, 255};
    }

    bool is_focused = (g_focused[0] && strcmp(g_focused, id) == 0);
    if (is_focused) {
        lua_getfield(L, 2, "focus_border");
        if (lua_istable(L, -1)) {
            parse_border_table(L, lua_gettop(L), &decl.border);
        } else if (decl.border.width.top == 0 && decl.border.width.left == 0) {
            decl.border.color = (Clay_Color){91, 156, 246, 255};
            decl.border.width.left = decl.border.width.right =
                decl.border.width.top = decl.border.width.bottom = 1;
        }
        lua_pop(L, 1);
    }

    Clay_TextElementConfig cfg;
    parse_text_config(L, 2, &cfg);
    cfg.wrapMode = multiline ? CLAY_TEXT_WRAP_WORDS : CLAY_TEXT_WRAP_NONE;

    Clay_ElementId eid = Clay_GetElementId(arena_clay_string(id));
    Clay__OpenElementWithId(eid);
    Clay__ConfigureOpenElement(decl);

    bool show_caret = false;
    if (is_focused) {
        uint64_t now = (g_vt && g_vt->now_ms && g_host) ? g_vt->now_ms(g_host) : SDL_GetTicks();
        show_caret = ((now / 530) % 2) == 0;
    }

    Clay_TextElementConfig draw_cfg = cfg;
    Clay_String cs;
    if (value_len == 0) {
        size_t plen = 0;
        lua_getfield(L, 2, "placeholder");
        const char *ph = lua_tolstring(L, -1, &plen);
        cs = arena_clay_lstring(ph, plen);
        lua_pop(L, 1);
        draw_cfg.textColor = opt_color(L, 2, "placeholder_color",
                                       (Clay_Color){cfg.textColor.r, cfg.textColor.g, cfg.textColor.b, 130});
    } else {
        cs = arena_clay_lstring(value, value_len);
    }
    Clay__OpenTextElement(cs, draw_cfg);

    if (is_focused && show_caret) {
        size_t last_off = 0;
        int nl_count = 0;
        for (size_t i = 0; i < value_len; i++) {
            if (value[i] == '\n') {
                nl_count++;
                last_off = i + 1;
            }
        }
        Clay_TextElementConfig mcfg = cfg;
        mcfg.wrapMode = CLAY_TEXT_WRAP_NONE;
        const char *last_ptr = (value_len > last_off) ? (value + last_off) : " ";
        int32_t last_len = (value_len > last_off) ? (int32_t)(value_len - last_off) : 1;
        Clay_Dimensions line_dims = harness_ui_measure_text(
            (Clay_StringSlice){last_len, last_ptr, last_ptr}, &mcfg, g_host);
        float text_w = (value_len > last_off) ? line_dims.width : 0.0f;
        float line_h = line_dims.height > 4.0f ? line_dims.height : ((float)cfg.fontSize + 4.0f);
        float caret_h = line_h - 2.0f;
        if (caret_h < (float)cfg.fontSize) {
            caret_h = (float)cfg.fontSize;
        }
        Clay_ElementData edata = Clay_GetElementData(eid);
        if (edata.found) {
            float max_w = edata.boundingBox.width - (float)decl.layout.padding.left -
                          (float)decl.layout.padding.right - 2.0f;
            if (max_w > 0.0f && text_w > max_w) {
                text_w = max_w;
            }
        }
        Clay_Color caret_col = (decl.border.color.a > 0.0f) ? decl.border.color : cfg.textColor;
        caret_col = opt_color(L, 2, "caret_color", caret_col);

        Clay_ElementDeclaration caret;
        memset(&caret, 0, sizeof(caret));
        caret.layout.sizing.width = (Clay_SizingAxis){.size = {.minMax = {2.0f, 2.0f}}, .type = CLAY__SIZING_TYPE_FIXED};
        caret.layout.sizing.height = (Clay_SizingAxis){.size = {.minMax = {caret_h, caret_h}}, .type = CLAY__SIZING_TYPE_FIXED};
        caret.backgroundColor = caret_col;
        caret.cornerRadius = (Clay_CornerRadius){1.0f, 1.0f, 1.0f, 1.0f};
        caret.floating.attachTo = CLAY_ATTACH_TO_PARENT;
        if (decl.layout.childAlignment.y == CLAY_ALIGN_Y_CENTER && nl_count == 0) {
            caret.floating.attachPoints.element = CLAY_ATTACH_POINT_LEFT_CENTER;
            caret.floating.attachPoints.parent = CLAY_ATTACH_POINT_LEFT_CENTER;
            caret.floating.offset.x = (float)decl.layout.padding.left + text_w + 1.0f;
            caret.floating.offset.y = 0.0f;
        } else {
            caret.floating.attachPoints.element = CLAY_ATTACH_POINT_LEFT_TOP;
            caret.floating.attachPoints.parent = CLAY_ATTACH_POINT_LEFT_TOP;
            caret.floating.offset.x = (float)decl.layout.padding.left + text_w + 1.0f;
            caret.floating.offset.y = (float)decl.layout.padding.top + (float)nl_count * line_h + 1.0f;
        }
        caret.floating.zIndex = 2;
        caret.floating.pointerCaptureMode = CLAY_POINTER_CAPTURE_MODE_PASSTHROUGH;
        Clay__OpenElement();
        Clay__ConfigureOpenElement(caret);
        Clay__CloseElement();
    }
    Clay__CloseElement();

    (void)entry_idx;
    (void)inputs_idx;
    lua_pushlstring(L, value, value_len);
    lua_settop(L, top + 1);
    return 1;
}

static int l_ui_on_click(lua_State *L) {
    const char *id = luaL_checkstring(L, 1);
    luaL_checktype(L, 2, LUA_TFUNCTION);
    lua_rawgeti(L, LUA_REGISTRYINDEX, g_click_ref);
    lua_pushvalue(L, 2);
    lua_setfield(L, -2, id);
    lua_pop(L, 1);
    return 0;
}

static int l_ui_is_hovered(lua_State *L) {
    const char *id = luaL_checkstring(L, 1);
    lua_pushboolean(L, Clay_PointerOver(Clay_GetElementId(clay_string(id))) ? 1 : 0);
    return 1;
}

static int l_ui_focus(lua_State *L) {
    if (lua_isnil(L, 1)) {
        g_focused[0] = '\0';
        return 0;
    }
    const char *id = luaL_checkstring(L, 1);
    snprintf(g_focused, sizeof(g_focused), "%s", id);
    return 0;
}

static int l_ui_focused_id(lua_State *L) {
    if (g_focused[0]) {
        lua_pushstring(L, g_focused);
    } else {
        lua_pushnil(L);
    }
    return 1;
}

static int l_ui_set_clipboard(lua_State *L) {
    const char *text = luaL_checkstring(L, 1);
    if (g_vt && g_vt->set_clipboard && g_host) {
        g_vt->set_clipboard(g_host, text);
    }
    return 0;
}

static int l_ui_get_clipboard(lua_State *L) {
    const char *text = (g_vt && g_vt->get_clipboard && g_host)
                           ? g_vt->get_clipboard(g_host)
                           : NULL;
    lua_pushstring(L, text ? text : "");
    return 1;
}

/* ---------------------------------------------------------------- ipc module */

static void json_add_string(luaL_Buffer *b, const char *s, size_t len) {
    luaL_addchar(b, '"');
    for (size_t i = 0; i < len; i++) {
        unsigned char c = (unsigned char)s[i];
        switch (c) {
        case '"': luaL_addstring(b, "\\\""); break;
        case '\\': luaL_addstring(b, "\\\\"); break;
        case '\b': luaL_addstring(b, "\\b"); break;
        case '\f': luaL_addstring(b, "\\f"); break;
        case '\n': luaL_addstring(b, "\\n"); break;
        case '\r': luaL_addstring(b, "\\r"); break;
        case '\t': luaL_addstring(b, "\\t"); break;
        default:
            if (c < 0x20) {
                char tmp[8];
                snprintf(tmp, sizeof(tmp), "\\u%04x", (unsigned)c);
                luaL_addstring(b, tmp);
            } else {
                luaL_addchar(b, (char)c);
            }
        }
    }
    luaL_addchar(b, '"');
}

static void encode_json(lua_State *L, int index, luaL_Buffer *b) {
    lua_pushvalue(L, index);
    int abs = lua_gettop(L);
    switch (lua_type(L, abs)) {
    case LUA_TNIL:
        luaL_addstring(b, "null");
        break;
    case LUA_TBOOLEAN:
        luaL_addstring(b, lua_toboolean(L, abs) ? "true" : "false");
        break;
    case LUA_TNUMBER: {
        double n = lua_tonumber(L, abs);
        if (!isfinite(n)) {
            luaL_addstring(b, "null");
        } else {
            char buf[64];
            snprintf(buf, sizeof(buf), "%.17g", n);
            luaL_addstring(b, buf);
        }
        break;
    }
    case LUA_TSTRING: {
        size_t len = 0;
        const char *s = lua_tolstring(L, abs, &len);
        json_add_string(b, s, len);
        break;
    }
    case LUA_TTABLE: {
        lua_Integer n = (lua_Integer)lua_rawlen(L, abs);
        if (n > 0) {
            luaL_addchar(b, '[');
            for (lua_Integer i = 1; i <= n; i++) {
                if (i > 1) {
                    luaL_addchar(b, ',');
                }
                lua_rawgeti(L, abs, i);
                encode_json(L, lua_gettop(L), b);
                lua_pop(L, 1);
            }
            luaL_addchar(b, ']');
        } else {
            luaL_addchar(b, '{');
            bool first = true;
            lua_pushnil(L);
            while (lua_next(L, abs) != 0) {
                const char *key = lua_tostring(L, -2);
                if (key) {
                    if (!first) {
                        luaL_addchar(b, ',');
                    }
                    first = false;
                    json_add_string(b, key, strlen(key));
                    luaL_addchar(b, ':');
                    encode_json(L, lua_gettop(L), b);
                }
                lua_pop(L, 1);
            }
            luaL_addchar(b, '}');
        }
        break;
    }
    default:
        luaL_addstring(b, "null");
        break;
    }
    lua_pop(L, 1);
}

static int l_ipc_send(lua_State *L) {
    size_t method_len = 0;
    const char *method = luaL_checklstring(L, 1, &method_len);
    if (!g_host || !g_vt || !g_vt->ipc_send_line) {
        lua_pushnil(L);
        lua_pushliteral(L, "ipc not available");
        return 2;
    }
    uint64_t id = ++g_host->next_request_id;
    luaL_Buffer b;
    luaL_buffinit(L, &b);
    luaL_addstring(&b, "{\"jsonrpc\":\"2.0\",\"id\":");
    char idbuf[32];
    snprintf(idbuf, sizeof(idbuf), "%llu", (unsigned long long)id);
    luaL_addstring(&b, idbuf);
    luaL_addstring(&b, ",\"method\":");
    json_add_string(&b, method, method_len);
    luaL_addstring(&b, ",\"params\":");
    encode_json(L, 2, &b);
    luaL_addstring(&b, "}\n");
    luaL_pushresult(&b);

    size_t len = 0;
    const char *line = lua_tolstring(L, -1, &len);
    bool sent = g_vt->ipc_send_line(g_host, line, len);
    lua_pop(L, 1);
    if (!sent) {
        lua_pushnil(L);
        lua_pushliteral(L, "ipc not connected");
        return 2;
    }
    lua_pushnumber(L, (lua_Number)id);
    return 1;
}

static int l_ipc_on(lua_State *L) {
    const char *event = luaL_checkstring(L, 1);
    luaL_checktype(L, 2, LUA_TFUNCTION);
    lua_rawgeti(L, LUA_REGISTRYINDEX, g_ipc_ref);
    lua_getfield(L, -1, event);
    if (!lua_istable(L, -1)) {
        lua_pop(L, 1);
        lua_newtable(L);
        lua_pushvalue(L, -1);
        lua_setfield(L, -3, event);
    }
    lua_pushvalue(L, 2);
    lua_rawseti(L, -2, (lua_Integer)lua_rawlen(L, -2) + 1);
    lua_pop(L, 2);
    return 0;
}

static int l_ipc_is_connected(lua_State *L) {
    bool connected = (g_vt && g_vt->ipc_is_connected && g_host)
                         ? g_vt->ipc_is_connected(g_host)
                         : false;
    lua_pushboolean(L, connected ? 1 : 0);
    return 1;
}

/* --------------------------------------------------------------- theme module */

static bool try_load_theme(lua_State *L, const char *path) {
    if (luaL_loadfile(L, path) != LUA_OK) {
        return false;
    }
    if (lua_pcall(L, 0, 1, 0) != LUA_OK) {
        return false;
    }
    return lua_istable(L, -1);
}

static int l_theme_load(lua_State *L) {
    const char *name = luaL_checkstring(L, 1);
    if (strlen(name) > 512) {
        lua_pushnil(L);
        lua_pushliteral(L, "theme name too long");
        return 2;
    }
    char path[2048];
    bool is_path = strchr(name, '/') != NULL || strstr(name, ".lua") != NULL;
    if (is_path) {
        int top = lua_gettop(L);
        if (try_load_theme(L, name)) {
            lua_pushvalue(L, -1);
            lua_rawseti(L, LUA_REGISTRYINDEX, g_theme_ref);
            return 1;
        }
        lua_settop(L, top);
    } else {
        const char *lua_root = (g_vt && g_vt->lua_dir && g_host) ? g_vt->lua_dir(g_host) : "ui/lua";
        const char *home = (g_vt && g_vt->home_dir && g_host) ? g_vt->home_dir(g_host) : "";
        for (int i = 0; i < 2; i++) {
            if (i == 0 && *home) {
                snprintf(path, sizeof(path), "%s/.harness/themes/%s.lua", home, name);
            } else {
                snprintf(path, sizeof(path), "%s/themes/%s.lua", lua_root, name);
            }
            int top = lua_gettop(L);
            if (try_load_theme(L, path)) {
                lua_pushvalue(L, -1);
                lua_rawseti(L, LUA_REGISTRYINDEX, g_theme_ref);
                return 1;
            }
            lua_settop(L, top);
        }
    }
    lua_pushnil(L);
    lua_pushfstring(L, "theme not found: %s", name);
    return 2;
}

static int l_theme_current(lua_State *L) {
    lua_rawgeti(L, LUA_REGISTRYINDEX, g_theme_ref);
    if (!lua_istable(L, -1)) {
        lua_pop(L, 1);
        lua_newtable(L);
        lua_pushvalue(L, -1);
        lua_rawseti(L, LUA_REGISTRYINDEX, g_theme_ref);
    }
    return 1;
}

static int l_theme_set_density(lua_State *L) {
    const char *preset = luaL_checkstring(L, 1);
    if (strcmp(preset, "compact") && strcmp(preset, "comfortable") && strcmp(preset, "zen")) {
        luaL_error(L, "theme.set_density: invalid preset %s", preset);
    }
    snprintf(g_density, sizeof(g_density), "%s", preset);
    return 0;
}

static int l_theme_density(lua_State *L) {
    lua_pushstring(L, g_density);
    return 1;
}

/* ---------------------------------------------------------------- host module */

static int l_host_log(lua_State *L) {
    const char *level = luaL_checkstring(L, 1);
    const char *msg = luaL_checkstring(L, 2);
    if (g_vt && g_vt->log_msg && g_host) {
        g_vt->log_msg(g_host, level, msg);
    } else {
        harness_host_log(level, msg);
    }
    return 0;
}

static int l_host_platform(lua_State *L) {
    lua_pushstring(L, g_host ? g_host->platform : "linux");
    return 1;
}

static int l_host_home_dir(lua_State *L) {
    const char *home = (g_vt && g_vt->home_dir && g_host)
                           ? g_vt->home_dir(g_host)
                           : (g_host ? g_host->home_dir : NULL);
    lua_pushstring(L, home ? home : "");
    return 1;
}

static int l_host_lua_dir(lua_State *L) {
    const char *dir = (g_vt && g_vt->lua_dir && g_host)
                          ? g_vt->lua_dir(g_host)
                          : (g_host && g_host->lua_dir[0] ? g_host->lua_dir : "ui/lua");
    lua_pushstring(L, dir);
    return 1;
}

static int cmp_str(const void *a, const void *b) {
    const char *const *sa = (const char *const *)a;
    const char *const *sb = (const char *const *)b;
    return strcmp(*sa, *sb);
}

static int l_host_list_dir(lua_State *L) {
    const char *path = luaL_checkstring(L, 1);
    lua_newtable(L);
    char *names[256];
    int count = 0;

#ifdef _WIN32
    char pattern[1100];
    snprintf(pattern, sizeof(pattern), "%s\\*", path);
    WIN32_FIND_DATAA fd;
    HANDLE h = FindFirstFileA(pattern, &fd);
    if (h != INVALID_HANDLE_VALUE) {
        do {
            if (fd.cFileName[0] == '.') continue;
            if (count < 256) {
                size_t n = strlen(fd.cFileName) + 1;
                names[count] = (char *)malloc(n);
                if (names[count]) {
                    memcpy(names[count], fd.cFileName, n);
                    count++;
                }
            }
        } while (FindNextFileA(h, &fd));
        FindClose(h);
    }
#else
    DIR *d = opendir(path);
    if (d) {
        struct dirent *ent;
        while ((ent = readdir(d)) != NULL) {
            if (ent->d_name[0] == '.') {
                continue;
            }
            if (count < 256) {
                size_t n = strlen(ent->d_name) + 1;
                names[count] = (char *)malloc(n);
                if (names[count]) {
                    memcpy(names[count], ent->d_name, n);
                    count++;
                }
            }
        }
        closedir(d);
    }
#endif
    if (count > 1) {
        qsort(names, (size_t)count, sizeof(names[0]), cmp_str);
    }
    for (int i = 0; i < count; i++) {
        lua_pushstring(L, names[i]);
        lua_rawseti(L, -2, i + 1);
        free(names[i]);
    }
    return 1;
}

static const char *opt_tbl_str(lua_State *L, int idx, const char *key) {
    lua_getfield(L, idx, key);
    const char *s = lua_tostring(L, -1);
    lua_pop(L, 1);
    return s;
}

static int l_host_set_fonts(lua_State *L) {
    luaL_checktype(L, 1, LUA_TTABLE);
    if (!g_vt || !g_vt->set_fonts || !g_host) {
        lua_pushboolean(L, 0);
        return 1;
    }
    HarnessFontSpec spec;
    memset(&spec, 0, sizeof(spec));
    spec.sans = opt_tbl_str(L, 1, "sans");
    spec.sans_bold = opt_tbl_str(L, 1, "sans_bold");
    spec.sans_italic = opt_tbl_str(L, 1, "sans_italic");
    spec.mono = opt_tbl_str(L, 1, "mono");
    spec.mono_bold = opt_tbl_str(L, 1, "mono_bold");
    spec.display = opt_tbl_str(L, 1, "display");
    spec.display_bold = opt_tbl_str(L, 1, "display_bold");
    bool ok = g_vt->set_fonts(g_host, &spec);
    lua_pushboolean(L, ok ? 1 : 0);
    return 1;
}

static int l_host_now_ms(lua_State *L) {
    uint64_t ms = (g_vt && g_vt->now_ms && g_host) ? g_vt->now_ms(g_host) : SDL_GetTicks();
    lua_pushnumber(L, (lua_Number)ms);
    return 1;
}

static int l_host_display_scale(lua_State *L) {
    float sc = (g_vt && g_vt->display_scale && g_host) ? g_vt->display_scale(g_host) : 1.0f;
    lua_pushnumber(L, (lua_Number)sc);
    return 1;
}

static int l_host_set_window_title(lua_State *L) {
    const char *title = luaL_checkstring(L, 1);
    if (g_vt && g_vt->set_window_title && g_host) {
        g_vt->set_window_title(g_host, title);
    }
    return 0;
}

static int l_host_reload_lua(lua_State *L) {
    (void)L;
    if (g_vt && g_vt->request_reload && g_host) {
        g_vt->request_reload(g_host);
    }
    return 0;
}

static int l_host_quit(lua_State *L) {
    (void)L;
    if (g_vt && g_vt->request_quit && g_host) {
        g_vt->request_quit(g_host);
    }
    return 0;
}

/* -------------------------------------------------------------- registration */

static void add_fn(lua_State *L, const char *name, lua_CFunction fn) {
    lua_pushcfunction(L, fn);
    lua_setfield(L, -2, name);
}

int harness_lua_register(lua_State *L, HarnessUIHost *host, const HarnessHostVTable *vtable) {
    if (!L) {
        return 0;
    }
    g_host = host;
    g_vt = vtable;

    lua_newtable(L);
    add_fn(L, "box", l_ui_box);
    add_fn(L, "text", l_ui_text);
    add_fn(L, "scroll", l_ui_scroll);
    add_fn(L, "input", l_ui_input);
    add_fn(L, "on_click", l_ui_on_click);
    add_fn(L, "is_hovered", l_ui_is_hovered);
    add_fn(L, "focus", l_ui_focus);
    add_fn(L, "focused_id", l_ui_focused_id);
    add_fn(L, "set_clipboard", l_ui_set_clipboard);
    add_fn(L, "get_clipboard", l_ui_get_clipboard);
    add_fn(L, "measure_text", l_ui_measure_text);
    lua_setglobal(L, "ui");

    lua_newtable(L);
    add_fn(L, "send", l_ipc_send);
    add_fn(L, "on", l_ipc_on);
    add_fn(L, "is_connected", l_ipc_is_connected);
    lua_setglobal(L, "ipc");

    lua_newtable(L);
    add_fn(L, "load", l_theme_load);
    add_fn(L, "current", l_theme_current);
    add_fn(L, "set_density", l_theme_set_density);
    add_fn(L, "density", l_theme_density);
    lua_setglobal(L, "theme");

    lua_newtable(L);
    add_fn(L, "log", l_host_log);
    add_fn(L, "platform", l_host_platform);
    add_fn(L, "home_dir", l_host_home_dir);
    add_fn(L, "lua_dir", l_host_lua_dir);
    add_fn(L, "list_dir", l_host_list_dir);
    add_fn(L, "set_fonts", l_host_set_fonts);
    add_fn(L, "now_ms", l_host_now_ms);
    add_fn(L, "display_scale", l_host_display_scale);
    add_fn(L, "set_window_title", l_host_set_window_title);
    add_fn(L, "reload_lua", l_host_reload_lua);
    add_fn(L, "quit", l_host_quit);
    lua_setglobal(L, "host");

    lua_newtable(L);
    g_click_ref = luaL_ref(L, LUA_REGISTRYINDEX);
    lua_newtable(L);
    g_input_ref = luaL_ref(L, LUA_REGISTRYINDEX);
    lua_newtable(L);
    g_ipc_ref = luaL_ref(L, LUA_REGISTRYINDEX);
    lua_newtable(L);
    g_inputs_ref = luaL_ref(L, LUA_REGISTRYINDEX);
    lua_newtable(L);
    g_theme_ref = luaL_ref(L, LUA_REGISTRYINDEX);
    return 0;
}

/* ---------------------------------------------------------------- dispatch */

static bool call_harness(lua_State *L, const char *name, int nargs) {
    if (!L) {
        return false;
    }
    int top = lua_gettop(L);
    int arg_base = top - nargs + 1;
    lua_getglobal(L, "harness");
    if (!lua_istable(L, -1)) {
        lua_settop(L, top);
        return false;
    }
    lua_getfield(L, -1, name);
    if (!lua_isfunction(L, -1)) {
        lua_settop(L, top);
        return false;
    }
    lua_remove(L, -2);
    if (nargs > 0) {
        lua_insert(L, arg_base);
    }
    if (lua_pcall(L, nargs, 0, 0) != 0) {
        report_lua_error(L, name);
        lua_settop(L, top);
        return false;
    }
    lua_settop(L, top);
    return true;
}

bool harness_lua_call_init(lua_State *L) { return call_harness(L, "on_init", 0); }

static void reset_frame_targets(lua_State *L) {
    lua_newtable(L);
    int clicks = luaL_ref(L, LUA_REGISTRYINDEX);
    lua_newtable(L);
    int inputs = luaL_ref(L, LUA_REGISTRYINDEX);
    if (g_click_ref != LUA_NOREF) {
        luaL_unref(L, LUA_REGISTRYINDEX, g_click_ref);
    }
    if (g_input_ref != LUA_NOREF) {
        luaL_unref(L, LUA_REGISTRYINDEX, g_input_ref);
    }
    g_click_ref = clicks;
    g_input_ref = inputs;
}

bool harness_lua_call_frame(lua_State *L, double dt_ms, int win_w, int win_h) {
    arena_reset();
    if (L) {
        reset_frame_targets(L);
    }
    lua_pushnumber(L, (lua_Number)dt_ms);
    lua_pushinteger(L, win_w);
    lua_pushinteger(L, win_h);
    return call_harness(L, "on_frame", 3);
}

static void input_call(lua_State *L, int entry_idx, const char *slot, const char *value) {
    lua_getfield(L, entry_idx, slot);
    if (lua_isfunction(L, -1)) {
        lua_pushstring(L, value);
        if (lua_pcall(L, 1, 0, 0) != 0) {
            report_lua_error(L, slot);
            lua_pop(L, 1);
        }
    } else {
        lua_pop(L, 1);
    }
}

static void input_update(lua_State *L, int mode, const char *text) {
    if (!g_focused[0]) {
        return;
    }
    int top = lua_gettop(L);
    lua_rawgeti(L, LUA_REGISTRYINDEX, g_inputs_ref);
    int inputs_idx = lua_gettop(L);
    lua_getfield(L, inputs_idx, g_focused);
    if (!lua_istable(L, -1)) {
        lua_settop(L, top);
        return;
    }
    int entry_idx = lua_gettop(L);
    lua_getfield(L, entry_idx, "value");
    size_t len = 0;
    const char *cur = lua_tolstring(L, -1, &len);
    if (!cur) {
        cur = "";
        len = 0;
    }
    lua_getfield(L, entry_idx, "multiline");
    bool multiline = lua_toboolean(L, -1) != 0;
    lua_pop(L, 1);

    if (mode == 3 && !multiline) {
        mode = 2; /* single-line input submits even with Shift */
    }

    luaL_Buffer b;
    luaL_buffinit(L, &b);
    if (mode == 0 && text) { /* append text */
        luaL_addlstring(&b, cur, len);
        luaL_addstring(&b, text);
    } else if (mode == 1) { /* backspace one UTF-8 codepoint */
        while (len > 0 && ((unsigned char)cur[len - 1] & 0xC0) == 0x80) {
            len--;
        }
        if (len > 0) {
            len--;
        }
        luaL_addlstring(&b, cur, len);
    } else if (mode == 3) { /* newline in multiline input */
        luaL_addlstring(&b, cur, len);
        luaL_addchar(&b, '\n');
    } else { /* unchanged (submit) */
        luaL_addlstring(&b, cur, len);
    }
    luaL_pushresult(&b);
    lua_pushvalue(L, -1);
    lua_setfield(L, entry_idx, "value");
    const char *new_value = lua_tostring(L, -1);
    if (mode == 2) {
        input_call(L, entry_idx, "on_submit", new_value ? new_value : "");
    } else {
        input_call(L, entry_idx, "on_change", new_value ? new_value : "");
    }
    lua_settop(L, top);
}

static void dispatch_clicks(lua_State *L) {
    int top = lua_gettop(L);
    bool hit_input = false;

    lua_rawgeti(L, LUA_REGISTRYINDEX, g_input_ref);
    lua_pushnil(L);
    while (lua_next(L, -2) != 0) {
        const char *id = lua_tostring(L, -2);
        if (id && Clay_PointerOver(Clay_GetElementId(clay_string(id)))) {
            snprintf(g_focused, sizeof(g_focused), "%s", id);
            hit_input = true;
        }
        lua_pop(L, 1);
    }
    lua_settop(L, top);

    lua_rawgeti(L, LUA_REGISTRYINDEX, g_click_ref);
    lua_pushnil(L);
    while (lua_next(L, -2) != 0) {
        const char *id = lua_tostring(L, -2);
        if (id && lua_isfunction(L, -1)) {
            Clay_ElementId eid = Clay_GetElementId(clay_string(id));
            if (Clay_PointerOver(eid)) {
                if (!hit_input) {
                    snprintf(g_focused, sizeof(g_focused), "%s", id);
                }
                lua_pushvalue(L, -1);
                if (lua_pcall(L, 0, 0, 0) != 0) {
                    report_lua_error(L, "on_click");
                    lua_pop(L, 1);
                }
            }
        }
        lua_pop(L, 1);
    }
    lua_settop(L, top);
}

bool harness_lua_call_event(lua_State *L, const char *event_type, const char *key_or_btn,
                            int x, int y, uint32_t mods, const char *text_utf8) {
    if (!L || !event_type) {
        return false;
    }
    bool shift = (mods & (SDL_KMOD_LSHIFT | SDL_KMOD_RSHIFT)) != 0;
    bool ctrl_or_gui = (mods & (SDL_KMOD_LCTRL | SDL_KMOD_RCTRL | SDL_KMOD_LGUI | SDL_KMOD_RGUI)) != 0;

    if (strcmp(event_type, "text") == 0 && text_utf8) {
        input_update(L, 0, text_utf8);
    } else if (strcmp(event_type, "key") == 0 && key_or_btn) {
        if (strcmp(key_or_btn, "Backspace") == 0) {
            input_update(L, 1, NULL);
        } else if (strcmp(key_or_btn, "Return") == 0 ||
                   strcmp(key_or_btn, "Enter") == 0 ||
                   strcmp(key_or_btn, "Keypad Enter") == 0) {
            input_update(L, shift ? 3 : 2, NULL);
        } else if (ctrl_or_gui && (strcmp(key_or_btn, "V") == 0 || strcmp(key_or_btn, "v") == 0)) {
            const char *clip = (g_vt && g_vt->get_clipboard && g_host)
                                   ? g_vt->get_clipboard(g_host)
                                   : NULL;
            if (clip && *clip) {
                input_update(L, 0, clip);
            }
        }
    } else if (strcmp(event_type, "mouse") == 0 && key_or_btn && strcmp(key_or_btn, "left") == 0) {
        dispatch_clicks(L);
    }

    lua_newtable(L);
    lua_pushstring(L, event_type);
    lua_setfield(L, -2, "type");
    if (key_or_btn) {
        lua_pushstring(L, key_or_btn);
        lua_setfield(L, -2, "key");
    }
    if (text_utf8) {
        lua_pushstring(L, text_utf8);
        lua_setfield(L, -2, "text");
    }
    lua_pushinteger(L, x);
    lua_setfield(L, -2, "x");
    lua_pushinteger(L, y);
    lua_setfield(L, -2, "y");
    lua_pushinteger(L, (lua_Integer)mods);
    lua_setfield(L, -2, "mods");
    return call_harness(L, "on_event", 1);
}

static bool extract_method(const char *line, size_t len, char *out, size_t cap) {
    static const char needle[] = "\"method\"";
    if (!line || cap == 0) {
        return false;
    }
    for (size_t i = 0; i + sizeof(needle) - 1 <= len; i++) {
        if (memcmp(line + i, needle, sizeof(needle) - 1) == 0) {
            size_t j = i + sizeof(needle) - 1;
            while (j < len && (line[j] == ' ' || line[j] == '\t' || line[j] == ':')) {
                j++;
            }
            if (j >= len || line[j] != '"') {
                return false;
            }
            j++;
            size_t n = 0;
            while (j < len && line[j] != '"' && n + 1 < cap) {
                if (line[j] == '\\' && j + 1 < len) {
                    j++;
                }
                out[n++] = line[j++];
            }
            out[n] = '\0';
            return n > 0;
        }
    }
    return false;
}

static void call_ipc_handlers(lua_State *L, const char *event, const char *line, size_t len) {
    int top = lua_gettop(L);
    lua_rawgeti(L, LUA_REGISTRYINDEX, g_ipc_ref);
    lua_getfield(L, -1, event);
    if (lua_istable(L, -1)) {
        lua_Integer n = (lua_Integer)lua_rawlen(L, -1);
        for (lua_Integer i = 1; i <= n; i++) {
            lua_rawgeti(L, -1, i);
            if (lua_isfunction(L, -1)) {
                lua_pushlstring(L, line, len);
                if (lua_pcall(L, 1, 0, 0) != 0) {
                    report_lua_error(L, "ipc.on handler");
                    lua_pop(L, 1);
                }
            } else {
                lua_pop(L, 1);
            }
        }
    }
    lua_settop(L, top);
}

bool harness_lua_call_ipc_line(lua_State *L, const char *json_line, size_t len) {
    if (!L || !json_line) {
        return false;
    }
    lua_pushlstring(L, json_line, len);
    bool ok = call_harness(L, "on_ipc_message", 1);
    char method[128];
    if (extract_method(json_line, len, method, sizeof(method))) {
        call_ipc_handlers(L, method, json_line, len);
    }
    return ok;
}

void harness_lua_call_ipc_event(lua_State *L, const char *event) {
    if (L && event) {
        call_ipc_handlers(L, event, "{}", 2);
    }
}

bool harness_lua_call_reload(lua_State *L) {
    return call_harness(L, "on_reload", 0);
}
