project('edisplay-kindle', ['c', 'cpp'], version: '0.1.0', default_options: ['cpp_std=c++11'], meson_version: '>=1.0')

gtk_dep = dependency('gtk+-2.0')
# The Kindle ships Amazon's own libcjson.so with a different struct layout and
# type constants than upstream cJSON. Linking it silently breaks every JSON
# type check, so upstream cJSON 1.7.18 is vendored and linked statically.
cjson_inc = include_directories('src/vendor')
# The Kindle SDK ships an old GLib without the modern GThread API, so the
# client uses POSIX threads for its worker and polls for finished results.
thread_dep = dependency('threads')

executable(
  'edisplay-kindle',
  'src/main.cpp',
  'src/scribe_client.cpp',
  'src/vendor/cJSON.c',
  include_directories: cjson_inc,
  dependencies: [gtk_dep, thread_dep],
  cpp_args: ['-D_GLIBCPP_USE_CXX11_ABI=0'],
  link_args: ['-static-libstdc++'],
  install: false,
)
