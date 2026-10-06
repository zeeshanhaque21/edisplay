project('edisplay-kindle', 'cpp', version: '0.1.0', default_options: ['cpp_std=c++11'], meson_version: '>=1.0')

gtk_dep = dependency('gtk+-2.0')
json_dep = dependency('cjson', required: false)
if not json_dep.found()
  json_dep = dependency('libcjson')
endif
thread_dep = dependency('gthread-2.0')

executable(
  'edisplay-kindle',
  'src/main.cpp',
  dependencies: [gtk_dep, json_dep, thread_dep],
  cpp_args: ['-D_GLIBCPP_USE_CXX11_ABI=0'],
  link_args: ['-static-libstdc++'],
  install: false,
)
