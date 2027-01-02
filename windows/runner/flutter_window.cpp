#pragma comment(lib, "winhttp.lib")
#include "flutter_window.h"

#include <dwmapi.h>
#include <flutter/event_channel.h>
#include <flutter/event_stream_handler_functions.h>
#include <flutter/method_channel.h>
#include <flutter/standard_method_codec.h>
#include <winhttp.h>

#include <cstdint>
#include <optional>
#include <string>

#include "flutter/generated_plugin_registrant.h"
#include "utils.h"

namespace {

std::optional<std::string> GetSystemProxy() {
  WINHTTP_CURRENT_USER_IE_PROXY_CONFIG net = {};
  if (!::WinHttpGetIEProxyConfigForCurrentUser(&net)) {
    return std::nullopt;
  }
  std::optional<std::string> proxy;
  if (net.lpszProxy != nullptr) {
    proxy = Utf8FromUtf16(net.lpszProxy);
    ::GlobalFree(net.lpszProxy);
  }
  if (net.lpszAutoConfigUrl != nullptr) {
    ::GlobalFree(net.lpszAutoConfigUrl);
  }
  if (net.lpszProxyBypass != nullptr) {
    ::GlobalFree(net.lpszProxyBypass);
  }
  return proxy;
}

std::optional<uint32_t> ReadColorArg(const flutter::EncodableValue* value) {
  if (value == nullptr) {
    return std::nullopt;
  }
  if (const auto* v = std::get_if<int64_t>(value)) {
    return static_cast<uint32_t>(*v);
  }
  if (const auto* v = std::get_if<int32_t>(value)) {
    return static_cast<uint32_t>(*v);
  }
  return std::nullopt;
}

}  // namespace

FlutterWindow::FlutterWindow(const flutter::DartProject& project)
    : project_(project) {}

FlutterWindow::~FlutterWindow() {}

bool FlutterWindow::OnCreate() {
  if (!Win32Window::OnCreate()) {
    return false;
  }

  const RECT frame = GetClientArea();

  // The size here must match the window dimensions to avoid unnecessary surface
  // creation / destruction in the startup path.
  flutter_controller_ = std::make_unique<flutter::FlutterViewController>(
      frame.right - frame.left, frame.bottom - frame.top, project_);
  // Ensure that basic setup of the controller was successful.
  if (!flutter_controller_->engine() || !flutter_controller_->view()) {
    return false;
  }
  RegisterPlugins(flutter_controller_->engine());

  // System proxy lookup channel (PicaComic native Windows feature).
  const flutter::MethodChannel<> proxy_channel(
      flutter_controller_->engine()->messenger(),
      "com.github.pacalini.pica_comic/proxy",
      &flutter::StandardMethodCodec::GetInstance());
  proxy_channel.SetMethodCallHandler(
      [](const flutter::MethodCall<>& call,
         const std::unique_ptr<flutter::MethodResult<>>& result) {
        const auto proxy = GetSystemProxy();
        if (proxy.has_value() && !proxy->empty()) {
          result->Success(flutter::EncodableValue(*proxy));
        } else {
          result->Success(flutter::EncodableValue("No Proxy"));
        }
      });

  // Mouse side-button event channel (PicaComic native Windows feature).
  flutter::EventChannel<> mouse_channel(
      flutter_controller_->engine()->messenger(),
      "com.github.pacalini.pica_comic/mouse",
      &flutter::StandardMethodCodec::GetInstance());
  auto mouse_handler = std::make_unique<
      flutter::StreamHandlerFunctions<flutter::EncodableValue>>(
      [this](const flutter::EncodableValue* arguments,
             std::unique_ptr<flutter::EventSink<flutter::EncodableValue>>&&
                 events) {
        mouse_events_ = std::move(events);
        return nullptr;
      },
      [this](const flutter::EncodableValue* arguments)
          -> std::unique_ptr<
              flutter::StreamHandlerError<flutter::EncodableValue>> {
        mouse_events_.reset();
        return nullptr;
      });
  mouse_channel.SetStreamHandler(std::move(mouse_handler));

  // DWM title bar color channel.
  const flutter::MethodChannel<> title_bar_channel(
      flutter_controller_->engine()->messenger(), "pica_comic/title_bar",
      &flutter::StandardMethodCodec::GetInstance());
  title_bar_channel.SetMethodCallHandler(
      [this](const flutter::MethodCall<>& call,
             const std::unique_ptr<flutter::MethodResult<>>& result) {
        const auto argb = ReadColorArg(call.arguments());
        if (!argb.has_value()) {
          result->Error("INVALID_ARGS", "Expected int32/int64 caption color");
          return;
        }
        const auto value = static_cast<COLORREF>(*argb);
        COLORREF color =
            RGB(GetRValue(value), GetGValue(value), GetBValue(value));
        ::DwmSetWindowAttribute(GetHandle(), DWMWA_CAPTION_COLOR, &color,
                                sizeof(color));
        ::RedrawWindow(GetHandle(), nullptr, nullptr,
                       RDW_FRAME | RDW_INVALIDATE | RDW_ALLCHILDREN);
        result->Success();
      });

  // Fullscreen toggle channel.
  const flutter::MethodChannel<> full_screen_channel(
      flutter_controller_->engine()->messenger(), "pica_comic/full_screen",
      &flutter::StandardMethodCodec::GetInstance());
  full_screen_channel.SetMethodCallHandler(
      [this](const flutter::MethodCall<>& call,
             const std::unique_ptr<flutter::MethodResult<>>& result) {
        const auto* raw = call.arguments();
        const auto* enable = raw ? std::get_if<bool>(raw) : nullptr;
        if (!enable) {
          result->Error("INVALID_ARGS", "Expected bool fullscreen flag");
          return;
        }
        if (*enable) {
          ::GetWindowRect(GetHandle(), &window_rect_);
          const int screen_width = ::GetSystemMetrics(SM_CXSCREEN);
          const int screen_height = ::GetSystemMetrics(SM_CYSCREEN);
          ::SetWindowLongW(GetHandle(), GWL_STYLE, WS_POPUP);
          ::SetWindowPos(GetHandle(), HWND_TOP, 0, 0, screen_width,
                         screen_height, SWP_SHOWWINDOW);
        } else {
          ::SetWindowLongW(GetHandle(), GWL_STYLE, WS_OVERLAPPEDWINDOW);
          ::SetWindowPos(GetHandle(), HWND_TOP, window_rect_.left,
                         window_rect_.top,
                         window_rect_.right - window_rect_.left,
                         window_rect_.bottom - window_rect_.top,
                         SWP_SHOWWINDOW);
        }
        result->Success();
      });

  SetChildContent(flutter_controller_->view()->GetNativeWindow());

  fw_shell_bridge_ = std::make_unique<FwShellBridge>(
      GetHandle(), flutter_controller_->engine()->messenger());

  // Initial window visibility is explicitly controlled by Dart
  // FwRuntimeCoordinator so `--fw-action hide` starts silently offscreen
  // without flashing on frame 1.
  flutter_controller_->engine()->SetNextFrameCallback([]() {});

  return true;
}

void FlutterWindow::OnDestroy() {
  mouse_events_.reset();
  if (fw_shell_bridge_) {
    fw_shell_bridge_->RemoveTray();
    fw_shell_bridge_.reset();
  }
  if (flutter_controller_) {
    flutter_controller_ = nullptr;
  }

  Win32Window::OnDestroy();
}

void FlutterWindow::NotifyMouseSideButton(int button_index) {
  if (mouse_events_ != nullptr) {
    mouse_events_->Success(flutter::EncodableValue(button_index));
  }
}

LRESULT
FlutterWindow::MessageHandler(HWND hwnd, UINT const message,
                              WPARAM const wparam,
                              LPARAM const lparam) noexcept {
  if (message == WM_PARENTNOTIFY) {
    const UINT button = GET_XBUTTON_WPARAM(wparam);
    if (button == XBUTTON1) {
      NotifyMouseSideButton(0);
    } else if (button == XBUTTON2) {
      NotifyMouseSideButton(1);
    }
  }

  if (fw_shell_bridge_) {
    std::optional<LRESULT> fw_result =
        fw_shell_bridge_->HandleWindowMessage(hwnd, message, wparam, lparam);
    if (fw_result) {
      return *fw_result;
    }
  }

  // Give Flutter, including plugins, an opportunity to handle window messages.
  if (flutter_controller_) {
    std::optional<LRESULT> result =
        flutter_controller_->HandleTopLevelWindowProc(hwnd, message, wparam,
                                                      lparam);
    if (result) {
      return *result;
    }
  }

  switch (message) {
    case WM_FONTCHANGE:
      if (flutter_controller_ && flutter_controller_->engine()) {
        flutter_controller_->engine()->ReloadSystemFonts();
      }
      break;
  }

  return Win32Window::MessageHandler(hwnd, message, wparam, lparam);
}
