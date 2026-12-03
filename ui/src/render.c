#include "render.h"

#include <string.h>

static TTF_Font *font_for(HarnessUIHost *host, uint16_t font_id) {
    if (font_id == g_harness_font_mono_id && host->font_mono) {
        return host->font_mono;
    }
    return host->font_sans ? host->font_sans : host->font_mono;
}

Clay_Dimensions harness_ui_measure_text(Clay_StringSlice text,
                                        Clay_TextElementConfig *config,
                                        void *userData) {
    Clay_Dimensions out = {0.0f, 0.0f};
    HarnessUIHost *host = (HarnessUIHost *)userData;
    if (!host || !config || !text.chars || text.length <= 0) {
        return out;
    }
    TTF_Font *font = font_for(host, config->fontId);
    if (!font) {
        out.height = (float)config->fontSize;
        return out;
    }
    TTF_SetFontSize(font, config->fontSize > 0 ? (float)config->fontSize : 16.0f);
    int width = 0;
    size_t measured = 0;
    if (TTF_MeasureString(font, text.chars, (size_t)text.length, 0, &width, &measured)) {
        out.width = (float)width;
    }
    out.height = (float)TTF_GetFontHeight(font);
    return out;
}

static SDL_Color clay_color(const Clay_Color *c) {
    SDL_Color out;
    out.r = (Uint8)(c->r < 0 ? 0 : (c->r > 255 ? 255 : c->r));
    out.g = (Uint8)(c->g < 0 ? 0 : (c->g > 255 ? 255 : c->g));
    out.b = (Uint8)(c->b < 0 ? 0 : (c->b > 255 ? 255 : c->b));
    out.a = (Uint8)(c->a < 0 ? 0 : (c->a > 255 ? 255 : c->a));
    return out;
}

static void draw_rect(HarnessUIHost *host, const Clay_BoundingBox *box, const Clay_Color *color) {
    SDL_FRect rect;
    rect.x = box->x;
    rect.y = box->y;
    rect.w = box->width;
    rect.h = box->height;
    if (rect.w <= 0 || rect.h <= 0) {
        return;
    }
    SDL_Color c = clay_color(color);
    SDL_SetRenderDrawBlendMode(host->renderer, SDL_BLENDMODE_BLEND);
    SDL_SetRenderDrawColor(host->renderer, c.r, c.g, c.b, c.a);
    SDL_RenderFillRect(host->renderer, &rect);
}

static void draw_border(HarnessUIHost *host, Clay_RenderCommand *cmd) {
    Clay_BorderRenderData *data = &cmd->renderData.border;
    Clay_BoundingBox b = cmd->boundingBox;
    Clay_Color color = data->color;
    if (data->width.left > 0) {
        Clay_BoundingBox r = {b.x, b.y, (float)data->width.left, b.height};
        draw_rect(host, &r, &color);
    }
    if (data->width.right > 0) {
        Clay_BoundingBox r = {b.x + b.width - (float)data->width.right, b.y,
                              (float)data->width.right, b.height};
        draw_rect(host, &r, &color);
    }
    if (data->width.top > 0) {
        Clay_BoundingBox r = {b.x, b.y, b.width, (float)data->width.top};
        draw_rect(host, &r, &color);
    }
    if (data->width.bottom > 0) {
        Clay_BoundingBox r = {b.x, b.y + b.height - (float)data->width.bottom,
                              b.width, (float)data->width.bottom};
        draw_rect(host, &r, &color);
    }
}

static void draw_text(HarnessUIHost *host, Clay_RenderCommand *cmd) {
    Clay_TextRenderData *data = &cmd->renderData.text;
    if (!host->text_engine || !data->stringContents.chars || data->stringContents.length <= 0) {
        return;
    }
    TTF_Font *font = font_for(host, data->fontId);
    if (!font) {
        return;
    }
    TTF_SetFontSize(font, data->fontSize > 0 ? (float)data->fontSize : 16.0f);
    TTF_Text *text = TTF_CreateText(host->text_engine, font,
                                    data->stringContents.chars,
                                    (size_t)data->stringContents.length);
    if (!text) {
        return;
    }
    Clay_Color c = data->textColor;
    TTF_SetTextColor(text, (Uint8)c.r, (Uint8)c.g, (Uint8)c.b, (Uint8)c.a);
    TTF_DrawRendererText(text, cmd->boundingBox.x, cmd->boundingBox.y);
    TTF_DestroyText(text);
}

void harness_ui_render(HarnessUIHost *host, Clay_RenderCommandArray *commands) {
    if (!host || !host->renderer || !commands) {
        return;
    }
    for (int32_t i = 0; i < commands->length; i++) {
        Clay_RenderCommand *cmd = Clay_RenderCommandArray_Get(commands, i);
        if (!cmd) {
            continue;
        }
        switch (cmd->commandType) {
        case CLAY_RENDER_COMMAND_TYPE_RECTANGLE:
            draw_rect(host, &cmd->boundingBox, &cmd->renderData.rectangle.backgroundColor);
            break;
        case CLAY_RENDER_COMMAND_TYPE_BORDER:
            draw_border(host, cmd);
            break;
        case CLAY_RENDER_COMMAND_TYPE_TEXT:
            draw_text(host, cmd);
            break;
        case CLAY_RENDER_COMMAND_TYPE_SCISSOR_START: {
            Clay_BoundingBox b = cmd->boundingBox;
            SDL_Rect clip;
            clip.x = (int)b.x;
            clip.y = (int)b.y;
            clip.w = (int)b.width;
            clip.h = (int)b.height;
            SDL_SetRenderClipRect(host->renderer, &clip);
            break;
        }
        case CLAY_RENDER_COMMAND_TYPE_SCISSOR_END:
            SDL_SetRenderClipRect(host->renderer, NULL);
            break;
        default:
            break;
        }
    }
}
