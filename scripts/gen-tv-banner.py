#!/usr/bin/env python3
"""Баннер Android TV 320x180 (drawable-xhdpi, как в руководстве Android).
Фон — градиент иконки Brod (ic_launcher_bg.xml: #0E4A52 -> #27B79A), знак — app/assets/app_icon.png, шрифт — Roboto Bold из ассетов приложения.
Запуск: python3 scripts/gen-tv-banner.py"""
import os
from PIL import Image, ImageDraw, ImageFont

root = os.path.join(os.path.dirname(os.path.abspath(__file__)), '..')
W, H = 320, 180
S = 4  # рисуем в 4x и уменьшаем: гладкие края
c0, c1 = (0x0E, 0x4A, 0x52), (0x27, 0xB7, 0x9A)
bg = Image.new('RGB', (W * S, H * S))
px = bg.load()
for y in range(H * S):
    for x in range(W * S):
        t = (x / (W * S) * W + y / (H * S) * H) / (W + H)  # диагональный градиент как в иконке
        px[x, y] = tuple(round(a + (b - a) * t) for a, b in zip(c0, c1))
icon = Image.open(os.path.join(root, 'app/assets/app_icon.png')).convert('RGBA')
isz = 96 * S
icon = icon.resize((isz, isz), Image.LANCZOS)
bg.paste(icon, (28 * S, (H * S - isz) // 2), icon)
d = ImageDraw.Draw(bg)
font = ImageFont.truetype(os.path.join(root, 'app/assets/fonts/Roboto-Bold.ttf'), 56 * S)
d.text((140 * S, H * S // 2), 'Brod', font=font, fill=(255, 255, 255), anchor='lm')
out = bg.resize((W, H), Image.LANCZOS)
dst = os.path.join(root, 'app/android/app/src/main/res/drawable-xhdpi/tv_banner.png')
out.save(dst, optimize=True)
print(dst, out.size)
