/*
 * C99 <-> Lua bridge implementing ui/include/lua_api.h.
 *
 * Only the modules declared in lua_api.h are exposed. All Lua callbacks run
 * on the main thread and are wrapped in pcall so a bad Lua script can never
 * take down the host or leave Clay elements unbalanced.
 */
#include "ui_host.h"
#include "clay.h"

#include <math.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

/* LuaJIT exposes the 5.1 length API under a different name. */
#if defined(LUA_VERSION_NUM) && LUA_VERSION_NUM < 502
#define lua_rawlen(L, idx) lua_objlen((L), (idx))
#endif

static HarnessUIHost *g_host = NULL;
static const HarnessHostVTable *g_vt = NULL;

static int g_click_ref = LUA_NOREF;      /* id -> function (rebuilt every frame) */
static int g_input_ref = LUA_NOREF;      /* id -> true (rebuilt every frame) */
static int g_ipc_ref = LUA_NOREF;        /* event -> {function,...} */
static int g_inputs_ref = LUA_NOREF;     /* id -> {value,on_change,on_submit} */
static int g_theme_ref = LUA_NOREF;      /* current theme table */

static char g_density[32] = "comfortable";
static char g_focused[128] = "";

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

static Clay_Padding make_padding(lua_State *L, int idx) {
    Clay_Padding p = {0, 0, 0, 0};
    lua_getfield(L, idx, "padding");
    if (lua_isnumber(L, -1)) {
        uint16_t v = (uint16_t)lua_tointeger(L, -1);
        p.left = p.right = p.top = p.bottom = v;
    } else if (lua_istable(L, -1)) {
        lua_getfield(L, -1, "l");
        p.left = (uint16_t)lua_tointeger(L, -1);
        lua_pop(L, 1);
        lua_getfield(L, -1, "r");
        p.right = (uint16_t)lua_tointeger(L, -1);
        lua_pop(L, 1);
        lua_getfield(L, -1, "t");
        p.top = (uint16_t)lua_tointeger(L, -1);
        lua_pop(L, 1);
        lua_getfield(L, -1, "b");
        p.bottom = (uint16_t)lua_tointeger(L, -1);
        lua_pop(L, 1);
    }
    lua_pop(L, 1);
    return p;
}

static bool get_element_id(lua_State *L, int idx, Clay_ElementId *out) {
    lua_getfield(L, idx, "id");
    if (lua_type(L, -1) == LUA_TSTRING) {
        size_t len = 0;
        const char *s = lua_tolstring(L, -1, &len);
        Clay_String cs;
        cs.isStaticallyAllocated = false;
        cs.length = (int32_t)len;
        cs.chars = s;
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

    lua_getfield(L, idx, "radius");
    double radius = lua_tonumber(L, -1);
    if (radius > 0) {
        decl->cornerRadius.topLeft = decl->cornerRadius.topRight =
            decl->cornerRadius.bottomLeft = decl->cornerRadius.bottomRight = (float)radius;
    }
    lua_pop(L, 1);

    lua_getfield(L, idx, "border");
    if (lua_istable(L, -1)) {
        decl->border.color = opt_color(L, lua_gettop(L), "color", (Clay_Color){80, 80, 90, 255});
        lua_getfield(L, -1, "width");
        uint16_t w = (uint16_t)lua_tointeger(L, -1);
        lua_pop(L, 1);
        decl->border.width.left = decl->border.width.right =
            decl->border.width.top = decl->border.width.bottom = w;
    }
    lua_pop(L, 1);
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
    memset(&config, 0, sizeof(config));
    config.textColor = (Clay_Color){230, 230, 235, 255};
    config.fontId = g_harness_font_sans_id;
    config.fontSize = 16;
    config.lineHeight = 0; /* 0 = auto font height in Clay */
    config.wrapMode = CLAY_TEXT_WRAP_WORDS;
    config.textAlignment = CLAY_TEXT_ALIGN_LEFT;

    if (lua_istable(L, 2)) {
        config.textColor = opt_color(L, 2, "color", config.textColor);
        lua_getfield(L, 2, "size");
        if (lua_isnumber(L, -1)) {
            config.fontSize = (uint16_t)lua_tointeger(L, -1);
        }
        lua_pop(L, 1);
        lua_getfield(L, 2, "font");
        const char *font = lua_tostring(L, -1);
        if (font && strcmp(font, "mono") == 0) {
            config.fontId = g_harness_font_mono_id;
        }
        lua_pop(L, 1);
        lua_getfield(L, 2, "wrap");
        const char *wrap = lua_tostring(L, -1);
        if (wrap && strcmp(wrap, "none") == 0) {
            config.wrapMode = CLAY_TEXT_WRAP_NONE;
        }
        lua_pop(L, 1);
        lua_getfield(L, 2, "align");
        const char *align = lua_tostring(L, -1);
        if (align && strcmp(align, "center") == 0) {
            config.textAlignment = CLAY_TEXT_ALIGN_CENTER;
        } else if (align && strcmp(align, "right") == 0) {
            config.textAlignment = CLAY_TEXT_ALIGN_RIGHT;
        }
        lua_pop(L, 1);
    }

    Clay_String cs;
    cs.isStaticallyAllocated = false;
    cs.length = (int32_t)len;
    cs.chars = text;
    Clay__OpenTextElement(cs, config);
    lua_settop(L, top);
    return 0;
}

static int l_ui_scroll(lua_State *L) {
    int top = lua_gettop(L);
    luaL_checktype(L, 2, LUA_TTABLE);
    const char *id = luaL_checkstring(L, 1);
    Clay_ElementDeclaration decl;
    apply_box_options(L, 2, &decl);

    bool vertical = true, horizontal = false, auto_bottom = false;
    lua_getfield(L, 2, "vertical");
    vertical = lua_toboolean(L, -1) != 0;
    lua_pop(L, 1);
    lua_getfield(L, 2, "horizontal");
    horizontal = lua_toboolean(L, -1) != 0;
    lua_pop(L, 1);
    lua_getfield(L, 2, "auto_bottom");
    auto_bottom = lua_toboolean(L, -1) != 0;
    lua_pop(L, 1);

    Clay_ElementId eid = Clay_GetElementId(clay_string(id));
    Clay__OpenElementWithId(eid);
    decl.clip.horizontal = horizontal;
    decl.clip.vertical = vertical;
    decl.clip.childOffset = Clay_GetScrollOffset();
    Clay__ConfigureOpenElement(decl);

    call_children(L, 3);
    if (auto_bottom) {
        Clay_ScrollContainerData data = Clay_GetScrollContainerData(eid);
        if (data.found && data.scrollPosition) {
            float max_y = data.contentDimensions.height - data.scrollContainerDimensions.height;
            /* Clay scroll offsets grow negative when scrolling down. */
            data.scrollPosition->y = max_y > 0 ? -max_y : 0;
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
    bool has_opts = lua_istable(L, 2);
    if (!has_opts) {
        lua_newtable(L);
        lua_insert(L, 2);
    }

    lua_rawgeti(L, LUA_REGISTRYINDEX, g_inputs_ref);
    int inputs_idx = lua_gettop(L);
    ensure_input_entry(L, id);
    int entry_idx = lua_gettop(L);

    /* opts.value is authoritative: Lua state drives the displayed text;
       C-side typing updates it via on_change and Lua passes it back next frame. */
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
        decl.layout.sizing.height.size.minMax.min = 30;
        decl.layout.sizing.height.size.minMax.max = 30;
        decl.layout.sizing.height.type = CLAY__SIZING_TYPE_FIXED;
    }
    if (decl.backgroundColor.a == 0) {
        decl.backgroundColor = (Clay_Color){32, 32, 38, 255};
    }
    Clay_Color text_color = opt_color(L, 2, "color", (Clay_Color){235, 235, 240, 255});
    int font_size = 16;
    lua_getfield(L, 2, "size");
    if (lua_isnumber(L, -1)) {
        font_size = (int)lua_tointeger(L, -1);
    }
    lua_pop(L, 1);
    uint16_t font_id = g_harness_font_sans_id;
    lua_getfield(L, 2, "font");
    const char *font_name = lua_tostring(L, -1);
    if (font_name && strcmp(font_name, "mono") == 0) {
        font_id = g_harness_font_mono_id;
    }
    lua_pop(L, 1);

    Clay_ElementId eid = Clay_GetElementId(clay_string(id));
    Clay__OpenElementWithId(eid);
    Clay__ConfigureOpenElement(decl);

    const char *shown = value;
    size_t shown_len = value_len;
    if (shown_len == 0) {
        lua_getfield(L, 2, "placeholder");
        shown = lua_tolstring(L, -1, &shown_len);
        if (!shown) {
            shown = "";
            shown_len = 0;
        }
        text_color.a = 160;
        // Pop after the text element is declared (pointer must stay alive).
    }
    Clay_TextElementConfig cfg;
    memset(&cfg, 0, sizeof(cfg));
    cfg.textColor = text_color;
    cfg.fontId = font_id;
    cfg.fontSize = (uint16_t)font_size;
    cfg.wrapMode = CLAY_TEXT_WRAP_NONE;
    Clay_String cs;
    cs.isStaticallyAllocated = false;
    cs.length = (int32_t)shown_len;
    cs.chars = shown;
    Clay__OpenTextElement(cs, cfg);
    if (value_len == 0) {
        lua_pop(L, 1); /* pop placeholder string/nil pushed above */
    }
    Clay__CloseElement();

    (void)inputs_idx;
    (void)entry_idx;
    lua_pushlstring(L, value, value_len);
    lua_settop(L, top + 1); /* keep only the return value */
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
    if (text) {
        lua_pushstring(L, text);
    } else {
        lua_pushliteral(L, "");
    }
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
        return false; /* error object left on stack; caller resets top */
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
        const char *bases[] = {"themes", "ui/lua/themes"};
        for (int i = 0; i < 2; i++) {
            if (g_host) {
                snprintf(path, sizeof(path), "%s/%s/%s.lua", g_host->home_dir, bases[i], name);
            } else {
                snprintf(path, sizeof(path), "%s/%s.lua", bases[i], name);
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
    lua_remove(L, -2); /* drop the harness table, keep the function */
    if (nargs > 0) {
        lua_insert(L, arg_base); /* move function below its arguments */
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

/* Click/input targets are per-frame: a closed modal must not keep its buttons. */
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
    luaL_Buffer b;
    luaL_buffinit(L, &b);
    if (mode == 0) { /* append text */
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
    } else { /* unchanged */
        luaL_addlstring(&b, cur, len);
    }
    luaL_pushresult(&b);
    lua_pushvalue(L, -1);
    lua_setfield(L, entry_idx, "value");
    size_t new_len = 0;
    const char *new_value = lua_tolstring(L, -1, &new_len);
    (void)new_len;
    if (mode == 2) {
        input_call(L, entry_idx, "on_submit", new_value);
    } else {
        input_call(L, entry_idx, "on_change", new_value);
    }
    (void)inputs_idx;
    lua_settop(L, top);
}

static void dispatch_clicks(lua_State *L) {
    int top = lua_gettop(L);

    /* Input boxes are focus targets even though they have no on_click fn. */
    lua_rawgeti(L, LUA_REGISTRYINDEX, g_input_ref);
    lua_pushnil(L);
    while (lua_next(L, -2) != 0) {
        const char *id = lua_tostring(L, -2);
        if (id && Clay_PointerOver(Clay_GetElementId(clay_string(id)))) {
            snprintf(g_focused, sizeof(g_focused), "%s", id);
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
                snprintf(g_focused, sizeof(g_focused), "%s", id);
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
    if (strcmp(event_type, "text") == 0 && text_utf8) {
        input_update(L, 0, text_utf8);
    } else if (strcmp(event_type, "key") == 0 && key_or_btn) {
        if (strcmp(key_or_btn, "Backspace") == 0) {
            input_update(L, 1, NULL);
        } else if (strcmp(key_or_btn, "Return") == 0 || strcmp(key_or_btn, "Enter") == 0) {
            input_update(L, 2, NULL);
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
    if (!ok) {
        /* harness.on_ipc_message missing is not fatal; still route ipc.on handlers. */
    }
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
