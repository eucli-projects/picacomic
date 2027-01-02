#include <flutter/dart_project.h>
#include <flutter/flutter_view_controller.h>
#include <windows.h>

#include "flutter_window.h"
#include "utils.h"

namespace {

class ScopedComInitializer {
 public:
  explicit ScopedComInitializer(DWORD coinit)
      : hr_(::CoInitializeEx(nullptr, coinit)) {}

  ~ScopedComInitializer() {
    if (SUCCEEDED(hr_)) {
      ::CoUninitialize();
    }
  }

  ScopedComInitializer(const ScopedComInitializer&) = delete;
  ScopedComInitializer& operator=(const ScopedComInitializer&) = delete;

  bool ok() const { return SUCCEEDED(hr_); }

 private:
  HRESULT hr_;
};

}  // namespace

int APIENTRY wWinMain(_In_ HINSTANCE instance, _In_opt_ HINSTANCE prev,
                      _In_ wchar_t *command_line, _In_ int show_command) {
  // Attach to console when present (e.g., 'flutter run') or create a
  // new console when running with a debugger.
  if (!::AttachConsole(ATTACH_PARENT_PROCESS) && ::IsDebuggerPresent()) {
    CreateAndAttachConsole();
  }

  // Clear any inherited WEBVIEW2_USER_DATA_FOLDER before Dart runs so poisoned
  // host environment variables can never leak into portable WebView2 storage.
  ::SetEnvironmentVariableW(L"WEBVIEW2_USER_DATA_FOLDER", nullptr);

  // Initialize COM via RAII guard declared before FlutterWindow so
  // ::CoUninitialize() always runs after window/plugin destruction, including
  // when window.Create(...) fails.
  ScopedComInitializer com(COINIT_APARTMENTTHREADED);
  if (!com.ok()) {
    return EXIT_FAILURE;
  }

  flutter::DartProject project(L"data");

  std::vector<std::string> command_line_arguments =
      GetCommandLineArguments();

  project.set_dart_entrypoint_arguments(std::move(command_line_arguments));

  FlutterWindow window(project);
  Win32Window::Point origin(10, 10);
  Win32Window::Size size(1280, 800);
  if (!window.Create(L"Pica Comic", origin, size)) {
    return EXIT_FAILURE;
  }
  window.SetQuitOnClose(true);

  ::MSG msg;
  while (::GetMessage(&msg, nullptr, 0, 0)) {
    ::TranslateMessage(&msg);
    ::DispatchMessage(&msg);
  }

  return EXIT_SUCCESS;
}
