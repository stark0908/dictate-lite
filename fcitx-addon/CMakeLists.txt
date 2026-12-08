cmake_minimum_required(VERSION 3.16)
project(GroqDictateInput VERSION 0.1.0 LANGUAGES CXX)

include(GNUInstallDirs)
find_package(Fcitx5Core 5.1 REQUIRED)
find_package(Fcitx5ModuleDBus REQUIRED)
find_package(Qt6 REQUIRED COMPONENTS Gui)
find_package(LayerShellQt 6.6 REQUIRED)

add_library(groqdictateinput MODULE dictation-input.cpp)
target_compile_features(groqdictateinput PRIVATE cxx_std_20)
target_link_libraries(groqdictateinput PRIVATE Fcitx5::Core Fcitx5::Module::DBus)

add_executable(dictate-lite-indicator recording-indicator.cpp)
target_compile_features(dictate-lite-indicator PRIVATE cxx_std_20)
target_link_libraries(dictate-lite-indicator PRIVATE Qt6::Gui LayerShellQt::Interface)

install(TARGETS groqdictateinput LIBRARY DESTINATION "${CMAKE_INSTALL_LIBDIR}/fcitx5")
install(TARGETS dictate-lite-indicator RUNTIME DESTINATION "${CMAKE_INSTALL_BINDIR}")
install(FILES groqdictateinput.conf DESTINATION "${CMAKE_INSTALL_DATADIR}/fcitx5/addon")
