#!/usr/bin/env python3
"""Portable source for the user-approved layout, independent of SQLite backups.

Provide local Inker template IDs and uploaded dot URLs to reproduce the design.
--check compares every editable widget against the live approved screen.
"""
from pathlib import Path
import os
import runpy
import sys

HERE = Path(__file__).resolve().parent
seed = runpy.run_path(str(HERE / 'seed-inker.py'))
style = runpy.run_path(str(HERE / 'style-dashboard.py'))
move = runpy.run_path(str(HERE / 'relocate-support.py'))
raised = runpy.run_path(str(HERE / 'raise-buttons.py'))
events = runpy.run_path(str(HERE / 'split-events.py'))


def approved_design(templates, dots):
    source = seed['design'](templates, dots)
    source.update(id=4, isTemplate=False)
    for widget in source['widgets']:
        widget['rotation'] = 0
        if widget['x'] == 1295 and widget['width'] == 125:
            widget['config'].update(borderRadius=0, fillColor='#000000')
    source['widgets'].sort(key=lambda widget: widget['zIndex'])
    source = move['relocate'](style['style'](source, templates))
    # Explicit user edits preserved in the approved design, not guessed defaults.
    source['widgets'] = [w for w in source['widgets'] if w['config'].get('text') != 'WEATHER / SPRINGFIELD']
    weather = next(w for w in source['widgets'] if w['templateId'] == templates['weather'])
    weather.update(x=74, y=266, width=331, height=244)
    frame = next(w for w in source['widgets'] if (w['x'], w['y'], w['width'], w['height']) == (100, 300, 610, 210))
    frame.update(x=92, width=327)
    source = raised['raise_buttons'](source)
    source = raised['strengthen_buttons'](events['split_events'](source))
    assert len(source['widgets']) == 197
    return source


if __name__ == '__main__':
    call = seed['call']
    token = call('/auth/login', {'pin': os.environ.get('INKER_REVIEW_PIN', '1111')})['token']
    templates = {w['name']: w['id'] for w in call('/widget-templates', token=token)['items']}
    saved = call('/screen-designs/4', token=token)
    dots = {'focus': next(w['config']['url'] for w in saved['widgets'] if w['templateId'] == templates['image'] and w['width'] == 12 and w['y'] == 828),
            'calendar': next(w['config']['url'] for w in saved['widgets'] if w['templateId'] == templates['image'] and w['width'] == 12 and w['y'] == 819)}
    source = approved_design(templates, dots)
    assert style['canonical'](source['widgets']) == style['canonical'](saved['widgets'])
    print('Portable approved design PASS: all 197 editable widgets match the saved user-approved layout.')
