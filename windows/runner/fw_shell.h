#ifndef RUNNER_FW_SHELL_H_
#define RUNNER_FW_SHELL_H_

#include <flutter/binary_messenger.h>
#include <flutter/encodable_value.h>
#include <flutter/method_channel.h>
#include <windows.h>

#include <memory>
#include <optional>
#include <string>

// FastWindow Win32 原生壳桥接：
// 负责 stdout 管道直写、独立启动模式系统托盘、物理像素窗口控制与多显示器查询。
class FwShellBridge {
 public:
  FwShellBridge(HWND hwnd, flutter::BinaryMessenger* messenger);
  ~FwShellBridge();

  FwShellBridge(const FwShellBridge&) = delete;
  FwShellBridge& operator=(const FwShellBridge&) = delete;

  // 在 FlutterWindow::MessageHandler 中调用以拦截自定义托盘消息。
  std::optional<LRESULT> HandleWindowMessage(HWND hwnd, UINT message,
                                             WPARAM wparam, LPARAM lparam);

  void RemoveTray();

 private:
  void HandleMethodCall(
      const flutter::MethodCall<flutter::EncodableValue>& call,
      std::unique_ptr<flutter::MethodResult<flutter::EncodableValue>> result);

  void InstallTray(const std::wstring& tooltip, const std::wstring& show_label,
                   const std::wstring& quit_label);
  void ShowTrayContextMenu();

  HWND hwnd_;
  std::unique_ptr<flutter::MethodChannel<flutter::EncodableValue>> channel_;
  std::shared_ptr<bool> alive_ = std::make_shared<bool>(true);
  UINT taskbar_created_message_ = 0;
  bool tray_installed_ = false;
  std::wstring tooltip_ = L"Pica Comic";
  std::wstring show_label_ = L"\x663E\x793A\x7A97\x53E3";
  std::wstring quit_label_ = L"\x9000\x51FA";
};

#endif  // RUNNER_FW_SHELL_H_
