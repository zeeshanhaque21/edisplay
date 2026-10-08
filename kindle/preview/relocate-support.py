#!/usr/bin/env python3
"""Move support tiles out of calendar lanes into a dedicated top row."""
import copy
import os
from pathlib import Path
import runpy
import sys

m = runpy.run_path(str(Path(__file__).with_name('style-dashboard.py')))
call, canonical, FIELDS = m['call'], m['canonical'], m['FIELDS']
TOP, HEIGHT = 650, 1050


def relocate(saved):
    result = {k: copy.deepcopy(saved[k]) for k in ('name', 'description', 'width', 'height', 'background', 'isTemplate')}
    widgets = [{k: copy.deepcopy(w[k]) for k in FIELDS if k in w} for w in saved['widgets']]
    result['widgets'] = widgets
    assert len(widgets) == 158 and (saved['width'], saved['height']) == (2480, 1860)
    clock = next(w for w in widgets if w['config'].get('display') == 'timelineAnalog')
    assert clock['y'] == 482, 'Already moved or edited; refusing to replace the layout.'

    def one(**attributes):
        found = [w for w in widgets if all(w.get(k) == v for k, v in attributes.items())]
        assert len(found) == 1, f'Ambiguous geometry: {attributes}'
        return found[0]

    def text(value):
        found = [w for w in widgets if w['config'].get('text') == value]
        assert len(found) == 1, f'Expected existing label {value}'
        return found[0]

    def at(y):
        return round(TOP + (y - 510) * HEIGHT / 1190)

    # Rescale only timeline primitives, keeping all support widgets independent.
    for w in widgets:
        x, y, width, height = (w[k] for k in ('x', 'y', 'width', 'height'))
        if x == 1238 and width == 4 and height == 1190:
            w.update(y=TOP, height=HEIGHT)
        elif x == 1225 and width == 30 and height == 2:
            w['y'] = at(y)
        elif x == 1295 and width == 125:
            w['y'] = at(y + 25) - 25
        elif x == 1300 and width == 130:
            w['y'] = at(y + 20) - 20
        elif x == 1234 and width == height == 12:
            w['y'] = at(y + 6) - 6
        elif x in (100, 1430) and width == 970 and height == 68:
            w.update(y=at(y + 8) - 8, height=60)
        elif x in (124, 1454) and width == 920 and height in (36, 30):
            title = height == 36
            w.update(y=at(y + 6) - 6 if title else at(y - 28) + 25,
                     height=34 if title else 28)
            w['config']['fontSize'] = 30 if title else 24
        elif x in (1216, 1253) and width == 12:
            w.update(y=at(y), height=at(y + height) - at(y))
        elif height == 2 and (x, width) in ((1070, 170), (1240, 190), (1216, 24), (1240, 25)):
            w['y'] = at(y)
    clock.update(y=TOP - 28, height=HEIGHT + 56)
    clock['config']['timelineHeight'] = HEIGHT

    for name in ('FOCUS LOG', 'CALENDAR'):
        w = text(name)
        w.update(y=540, height=64)
        w['config']['fontSize'] = 44
    for name in ('Actual time / 1h 45m today', 'Primary / Partner / Family'):
        w = text(name)
        w.update(y=602, height=44)
        w['config']['fontSize'] = 28
    one(x=2150, y=309, width=270).update(y=540)
    text('+ Event').update(y=558)

    one(x=100, y=1298, width=970, height=210).update(y=300, width=610)
    text('WEATHER / SPRINGFIELD').update(y=304, width=566)
    weather = one(x=110, y=1352, width=950)
    weather.update(y=350, width=590, height=154)
    one(x=1430, y=1352, width=970, height=348).update(x=1780, y=300, width=620, height=210)
    text('PICTURE').update(x=1804, y=304, width=572)
    one(x=1450, y=1368, width=930).update(x=1796, y=348, width=588, height=122)
    text('Upload an image or paste its URL').update(x=1804, y=474, width=572, height=32)
    text('Upload an image or paste its URL')['config']['fontSize'] = 22
    text('DAILY TRACKERS').update(x=750, y=304, width=970, height=38)
    text('Separate end-of-day check-ins').update(x=750, y=344, width=970, height=34)
    for i, name in enumerate(('Alpha', 'Bravo', 'Charlie')):
        old, new = 100 + i * 332, 750 + i * 332
        one(x=old, y=1604, width=306).update(x=new, y=390, height=120)
        text(f'{name}: X days').update(x=new + 18, y=402)
        one(x=old + 18, y=1654, width=270).update(x=new + 18, y=454)

    # Every secondary tile is above the column headings and the 6 AM tick.
    assert weather['y'] + weather['height'] < 540
    assert all(w['y'] + w['height'] <= 540 for w in widgets if w['config'].get('text') in (
        'PICTURE', 'WEATHER / SPRINGFIELD', 'DAILY TRACKERS', 'Separate end-of-day check-ins',
        'Alpha: X days', 'Bravo: X days', 'Charlie: X days', 'Check-in pending'))
    assert all(0 <= w['x'] and 0 <= w['y'] and w['x'] + w['width'] <= 2480
               and w['y'] + w['height'] <= 1860 for w in widgets)
    return result


if __name__ == '__main__':
    token = call('/auth/login', {'pin': os.environ.get('INKER_REVIEW_PIN', '1111')})['token']
    saved = call('/screen-designs/4', token=token)
    payload = relocate(saved)
    print('Checked: all support tiles above 540; full 6 AM to midnight event lanes begin at 650.')
    if '--apply' in sys.argv:
        assert call('/screen-designs/4', token=token) == saved, 'Design changed during preparation.'
        call('/screen-designs/4', payload, token, method='PUT')
        assert canonical(call('/screen-designs/4', token=token)['widgets']) == canonical(payload['widgets'])
        print('Saved support row without changing weather or picture settings.')
