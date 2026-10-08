#!/usr/bin/env python3
"""Regression checks for styled widgets and the layer-number save fix."""
import copy
import json
import os
from pathlib import Path
import runpy
import sqlite3
import urllib.error
import uuid

m = runpy.run_path(str(Path(__file__).with_name('style-dashboard.py')))
call = m['call']
token = call('/auth/login', {'pin': os.environ.get('INKER_REVIEW_PIN', '1111')})['token']
templates = {w['name']: w['id'] for w in call('/widget-templates', token=token)['items']}
actual = call('/screen-designs/4', token=token)
data = Path(__file__).resolve().parents[1] / 'reference/inker-preview-data'
approved = data / 'before-raised-buttons.sqlite'
columns = data / 'before-event-columns.sqlite'
backup = columns if columns.exists() else approved if approved.exists() else data / 'before-weather-trackers.sqlite'
with sqlite3.connect(f'file:{backup}?mode=ro', uri=True) as db:
    db.row_factory = sqlite3.Row
    baseline = dict(db.execute('SELECT * FROM screen_designs WHERE id=4').fetchone())
    baseline['isTemplate'] = bool(baseline['is_template'])
    baseline['widgets'] = [dict(templateId=w['template_id'], x=w['x'], y=w['y'],
        width=w['width'], height=w['height'], rotation=w['rotation'],
        zIndex=w['z_index'], config=json.loads(w['config'])) for w in
        db.execute('SELECT * FROM screen_widgets WHERE screen_design_id=4 ORDER BY z_index, id')]
if columns.exists():
    split = runpy.run_path(str(Path(__file__).with_name('split-events.py')))
    raised = runpy.run_path(str(Path(__file__).with_name('raise-buttons.py')))
    if not any(w['config'].get('backgroundColor') == '#888888' for w in baseline['widgets']):
        baseline = raised['raise_buttons'](baseline)
    expected = raised['strengthen_buttons'](split['split_events'](baseline))
elif approved.exists():
    raised = runpy.run_path(str(Path(__file__).with_name('raise-buttons.py')))
    expected = raised['raise_buttons'](baseline)
else:
    expected = m['style'](baseline, templates)
    relocation = runpy.run_path(str(Path(__file__).with_name('relocate-support.py')))
    expected = relocation['relocate'](expected)
assert m['canonical'](actual['widgets']) == m['canonical'](expected['widgets'])
print('Layout PASS: split event columns and stronger buttons; weather, tracker, image and timeline widgets preserved.' if columns.exists() else
      'Layout PASS: all approved widgets and weather resizing preserved; only four raised-button effects added.' if approved.exists() else
      'Layout PASS: support tiles above event lanes, shared timeline geometry, Springfield settings, picture URL and three separate trackers.')

# Use an owned temporary design, never mutate screen 4 to test validation.
name = 'Layer regression ' + uuid.uuid4().hex
draft = dict(name=name, width=2480, height=1860, background='#FFFFFF', widgets=[
    dict(templateId=templates['rectangle'], x=100, y=100, width=200, height=200,
         config=dict(backgroundColor='#EEEEEE'), zIndex=140),
    dict(templateId=templates['rectangle'], x=400, y=100, width=200, height=200,
         config=dict(backgroundColor='#FFFFFF'), zIndex=141)])
owned = call('/screen-designs', draft, token)
try:
    assert [w['zIndex'] for w in call(f"/screen-designs/{owned['id']}", token=token)['widgets']] == [140, 141]
    call(f"/screen-designs/{owned['id']}", draft, token, method='PUT')
    for invalid in (-1, 2147483648, 1.5):
        bad = copy.deepcopy(draft)
        bad['widgets'][0]['zIndex'] = invalid
        try:
            call(f"/screen-designs/{owned['id']}", bad, token, method='PUT')
        except urllib.error.HTTPError as error:
            assert error.code == 400
        else:
            raise AssertionError(f'Invalid layer {invalid} was accepted')
    readback = call(f"/screen-designs/{owned['id']}", token=token)
    assert readback['name'] == name and [w['zIndex'] for w in readback['widgets']] == [140, 141]
    print('Layer save PASS: create/update accept 140/141; negative, overflow and fractional values rejected without changing saved state.')
finally:
    verified = call(f"/screen-designs/{owned['id']}", token=token)
    assert verified['name'] == name, 'Do not remove a design not owned by this check.'
    call(f"/screen-designs/{owned['id']}", token=token, method='DELETE')
    print('Removed only the verified temporary regression design.')
