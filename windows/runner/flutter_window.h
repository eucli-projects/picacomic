#ifndef RUNNER_FLUTTER_WINDOW_H_
#define RUNNER_FLUTTER_WINDOW_H_

#include <flutter/dart_project.h>
#include <flutter/encodable_value.h>
#include <flutter/event_sink.h>
#include <flutter/flutter_view_controller.h>

#include <memory>

#include "fw_shell.h"
#include "win32_window.h"

// A window that hosts the PicaComic Flutter view and FastWindow shell bridge.
class FlutterWindow : public Win32Window {
 public:
  // Creates a new FlutterWindow hosting a Flutter view running |project|.
  explicit FlutterWindow(const flutter::DartProject& project);
  virtual ~FlutterWindow();

 protected:
  // Win32Window:
  bool OnCreate() override;
  void OnDestroy() override;
  LRESULT MessageHandler(HWND window, UINT const message, WPARAM const wparam,
                         LPARAM const lparam) noexcept override;

 private:
  void NotifyMouseSideButton(int button_index);

  // The project to run.
  flutter::DartProject project_;

  // The Flutter instance hosted by this window.
  std::unique_ptr<flutter::FlutterViewController> flutter_controller_;

  // FastWindow Win32 native shell bridge (stdout pipe, tray, physical bounds).
  std::unique_ptr<FwShellBridge> fw_shell_bridge_;

  // PicaComic mouse side-button EventSink (owned safely by window lifetime).
  std::unique_ptr<flutter::EventSink<flutter::EncodableValue>> mouse_events_;

  // Saved window rect prior to fullscreen toggle.
  RECT window_rect_ = {};
};

#endif  // RUNNER_FLUTTER_WINDOW_H_
