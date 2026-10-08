#!/usr/bin/env python3
"""Style screen 4, preserving the user's weather/image settings and timeline.

Run without flags to inspect; --apply updates only the inspected local design.
The tracker cards are explicitly design placeholders, not persisted counters.
"""
import copy
import sys
import os
import json
import runpy
from pathlib import Path

api = runpy.run_path(str(Path(__file__).with_name('seed-inker.py')))
call = api['call']
FIELDS = ('templateId', 'x', 'y', 'width', 'height', 'config', 'zIndex', 'rotation')


def canonical(widgets):
    # API reads sort by z-index; layer order within each z-index remains unchanged.
    return [json.dumps({k: w[k] for k in FIELDS if k in w}, sort_keys=True)
            for w in sorted(widgets, key=lambda w: w['zIndex'])]


def style(saved, templates):
    assert saved['id'] == 4 and (saved['width'], saved['height']) == (2480, 1860)
    widgets = [{k: copy.deepcopy(w[k]) for k in FIELDS if k in w} for w in saved['widgets']]
    assert not any(w['config'].get('text') == 'DAILY TRACKERS' for w in widgets), 'Already styled; refusing to overwrite edits.'
    weather = [w for w in widgets if w['templateId'] == templates['weather']]
    pictures = [w for w in widgets if w['templateId'] == templates['image'] and w['width'] > 100]
    # Recover the two unsaved additions inspected before the preview restart.
    # Restarting Inker invalidates its disposable JWT and redirects the designer.
    if not weather and not pictures:
        assert len(widgets) == 140, 'Unexpected design; do not reconstruct over user edits.'
        weather = [dict(templateId=templates['weather'], x=1077, y=58, width=297,
                        height=209, zIndex=140, rotation=0, config=dict(
                            location='Springfield, United States', latitude=40.71283,
                            longitude=-74.0060, units='imperial', showIcon=True,
                            showTemperature=True, showCondition=True,
                            showHumidity=True, fontSize=32))]
        pictures = [dict(templateId=templates['image'], x=1977, y=1482, width=423,
                         height=265, zIndex=141, rotation=0,
                         config=dict(url='', fit='contain', backgroundColor='#FFFFFF'))]
        widgets.extend(weather + pictures)
    assert len(weather) == len(pictures) == 1 and len(widgets) == 142
    weather_config = copy.deepcopy(weather[0]['config'])
    picture_config = copy.deepcopy(pictures[0]['config'])
    weather[0].update(x=110, y=1352, width=950, height=154, zIndex=10)
    weather[0]['config']['fontSize'] = 52
    pictures[0].update(x=1450, y=1368, width=930, height=255, zIndex=10)

    def add(kind, x, y, width, height, config, layer=3):
        widgets.append(dict(templateId=templates[kind], x=x, y=y, width=width,
                            height=height, config=config, zIndex=layer, rotation=0))

    def text(value, x, y, width, size=28, bold=False, height=44):
        add('text', x, y, width, height, dict(text=value, fontFamily='sans-serif',
            fontSize=size, fontWeight='bold' if bold else 'normal', textAlign='left',
            color='#000000', verticalAlign='middle'))

    def rect(x, y, width, height, fill='#FFFFFF', border=1):
        add('rectangle', x, y, width, height, dict(backgroundColor=fill,
            borderColor='#AAAAAA', borderWidth=border), 0)

    rect(100, 1298, 970, 210, '#F7F7F7')
    text('WEATHER / SPRINGFIELD', 124, 1306, 920, 26, True)
    text('PICTURE', 1430, 1298, 970, 26, True)
    rect(1430, 1352, 970, 348)
    text('Upload an image or paste its URL', 1454, 1646, 900, 24)
    text('DAILY TRACKERS', 100, 1520, 550, 26, True)
    text('Separate end-of-day check-ins', 100, 1558, 970, 24)
    for i, name in enumerate(('Alpha', 'Bravo', 'Charlie')):
        x = 100 + i * 332
        rect(x, 1604, 306, 96)
        text(f'{name}: X days', x + 18, 1612, 270, 30, True)
        text('Check-in pending', x + 18, 1654, 270, 22, height=34)
    # Counts and confirmations are not connected in this design-only sandbox.
    footer = next(w for w in widgets if w['config'].get('text', '').startswith('16-LEVEL GRAYSCALE'))
    footer['config']['text'] = '16 GRAYS / live clock & weather / sample events / trackers & controls are preview only'
    assert {k: v for k, v in weather[0]['config'].items() if k != 'fontSize'} == {
        k: v for k, v in weather_config.items() if k != 'fontSize'}
    assert pictures[0]['config'] == picture_config
    assert all(0 <= w['x'] and 0 <= w['y'] and w['x'] + w['width'] <= 2480
               and w['y'] + w['height'] <= 1860 for w in widgets)
    for a, b in zip(widgets[:140], saved['widgets'][:140]):
        if b['config'].get('text', '').startswith('16-LEVEL GRAYSCALE'):
            continue
        assert a == {k: b[k] for k in FIELDS if k in b}, 'Existing timeline/header changed.'
    payload = {k: copy.deepcopy(saved[k]) for k in ('name', 'description', 'width', 'height', 'background', 'isTemplate')}
    payload['widgets'] = widgets
    return payload


if __name__ == '__main__':
    token = call('/auth/login', {'pin': os.environ.get('INKER_REVIEW_PIN', '1111')})['token']
    saved = call('/screen-designs/4', token=token)
    templates = {w['name']: w['id'] for w in call('/widget-templates', token=token)['items']}
    payload = style(saved, templates)
    print(f"Checked layout: {len(payload['widgets'])} widgets; weather settings and picture URL preserved.")
    if '--apply' in sys.argv:
        assert call('/screen-designs/4', token=token) == saved, 'Design changed while preparing update.'
        call('/screen-designs/4', payload, token, method='PUT')
        actual = call('/screen-designs/4', token=token)
        assert canonical(actual['widgets']) == canonical(payload['widgets'])
        print('Styled local screen 4. Tracker cards use X, not invented personal counts.')
