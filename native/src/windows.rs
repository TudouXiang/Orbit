//! Native Orbit integration. Only the hidden window's thread owns the icon,
//! global key, menu and clipboard. Menu contents come from the last in-memory
//! dashboard snapshot; opening a menu never waits for the HTTP service.
use raw_window_handle::{HasWindowHandle, RawWindowHandle};
use serde_json::Value;
use std::{
    cell::{Cell, OnceCell, RefCell},
    collections::HashSet,
    mem::{size_of, zeroed},
    ptr::{null, null_mut},
    sync::{
        atomic::{AtomicBool, Ordering},
        mpsc::{self, Sender, SyncSender},
        Arc, Mutex, OnceLock,
    },
    thread,
};
use windows_sys::{
    w,
    Win32::{
        Foundation::*,
        Graphics::{Dwm::*, Gdi::*},
        System::{
            Com::{CoInitializeEx, CoUninitialize, COINIT_APARTMENTTHREADED},
            DataExchange::{CloseClipboard, EmptyClipboard, OpenClipboard, SetClipboardData},
            LibraryLoader::GetModuleHandleW,
            Memory::{GlobalAlloc, GlobalLock, GlobalUnlock, GMEM_MOVEABLE},
            Threading::*,
        },
        UI::{
            Accessibility::{HCF_HIGHCONTRASTON, HIGHCONTRASTW},
            Controls::{DRAWITEMSTRUCT, MEASUREITEMSTRUCT, ODS_FOCUS, ODS_SELECTED, ODT_MENU},
            HiDpi::{
                GetDpiForMonitor, GetDpiForWindow, SetThreadDpiAwarenessContext,
                DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2, MDT_EFFECTIVE_DPI,
            },
            Input::KeyboardAndMouse::*,
            Shell::*,
            WindowsAndMessaging::*,
        },
    },
};

#[derive(Debug, Clone, PartialEq, Eq)]
pub enum Event {
    Show,
    Web,
    Exit,
    Palette,
    Status(String),
}

fn wide(s: &str) -> Vec<u16> {
    s.encode_utf16().chain(Some(0)).collect()
}

// Never send commands, executable paths, userinfo or arbitrary URL schemes
// to ShellExecute. Parse the complete authority before handing it to Windows.
fn web_url(address: &str) -> Option<String> {
    if !(address.starts_with("http://") || address.starts_with("https://"))
        || address.len() > 8192
        || address.contains(['\\', '"'])
        || address.chars().any(char::is_control)
    {
        return None;
    }
    let authority = address.split_once("://")?.1.split(['/', '?', '#']).next()?;
    if authority.is_empty() || authority.contains('@') || authority.contains(char::is_whitespace) {
        return None;
    }
    let parsed = url::Url::parse(address).ok()?;
    if !parsed.has_host()
        || !parsed.username().is_empty()
        || parsed.password().is_some()
        || parsed.port() == Some(0)
    {
        return None;
    }
    Some(parsed.to_string())
}

pub fn open(address: &str) {
    if let Some(url) = web_url(address) {
        let result = unsafe {
            ShellExecuteW(
                null_mut(),
                w!("open"),
                wide(&url).as_ptr(),
                null(),
                null(),
                SW_SHOWNORMAL,
            )
        };
        if (result as isize) > 32 {
            return;
        }
    }
    unsafe {
        MessageBoxW(
            null_mut(),
            w!("无法打开网页，请检查地址和默认浏览器设置。"),
            w!("Orbit"),
            MB_ICONWARNING | MB_SETFOREGROUND,
        );
    }
}

fn service_address(protocol: &str, port: u16, path: &str) -> Option<String> {
    if port == 0 {
        return None;
    }
    if protocol == "tcp" {
        return Some(format!("127.0.0.1:{port}"));
    }
    if !matches!(protocol, "http" | "https")
        || path.len() > 1024
        || (!path.is_empty() && !path.starts_with('/'))
        || path.starts_with("//")
        || path.contains(['\\', '"'])
        || path.chars().any(char::is_control)
    {
        return None;
    }
    for (i, b) in path.bytes().enumerate() {
        if b == b'%'
            && !path
                .as_bytes()
                .get(i + 1..i + 3)
                .is_some_and(|hex| hex.iter().all(u8::is_ascii_hexdigit))
        {
            return None;
        }
    }
    let base = format!("{protocol}://127.0.0.1:{port}");
    if path.is_empty() {
        return Some(base);
    }
    // URL serialization normalizes default ports. Keep the explicit port for
    // copy/paste and encode only the service's relative path/query/fragment.
    let parsed = url::Url::parse(&format!("{base}{path}")).ok()?;
    Some(format!("{base}{}", &parsed[url::Position::BeforePath..]))
}

fn menu_label(name: &str, port: u16) -> String {
    let label: String = name
        .chars()
        .map(|c| if c.is_control() { ' ' } else { c })
        .collect();
    format!("{}  ·  {port}", label.replace('&', "&&"))
}

struct Service {
    title: String,
    address: String,
    copy_only: bool,
    online: bool,
}

#[derive(Default)]
struct Snapshot {
    entries: Vec<Service>,
    unknown: bool,
}

impl Snapshot {
    fn from_state(state: &Value) -> Self {
        let ports: HashSet<_> = state["ports"]
            .as_array()
            .into_iter()
            .flatten()
            .filter_map(|p| p["port"].as_u64())
            .collect();
        let unknown =
            !state["ports"].is_array() && !state["warning"].as_str().unwrap_or("").is_empty();
        let entries = state["config"]["services"]
            .as_array()
            .into_iter()
            .flatten()
            .filter_map(|s| {
                let port = u16::try_from(s["port"].as_u64()?).ok()?;
                let protocol = s["protocol"].as_str()?;
                let address = crate::services::magpie_gateway(state, port).or_else(|| {
                    service_address(protocol, port, s["path"].as_str().unwrap_or(""))
                })?;
                Some(Service {
                    title: menu_label(s["name"].as_str()?, port),
                    address,
                    copy_only: protocol == "tcp",
                    online: ports.contains(&u64::from(port)),
                })
            })
            .collect();
        Self { entries, unknown }
    }
}

static SERVICES: Mutex<Option<Arc<Snapshot>>> = Mutex::new(None);

pub fn update_services(state: &Value) {
    let next = Arc::new(Snapshot::from_state(state));
    *SERVICES.lock().unwrap_or_else(|e| e.into_inner()) = Some(next);
}

#[derive(Clone, Copy)]
struct Shortcut {
    name: &'static str,
    modifiers: u32,
    key: u32,
}

const KEYS: [Shortcut; 3] = [
    Shortcut {
        name: "Alt+Space",
        modifiers: MOD_ALT,
        key: VK_SPACE as u32,
    },
    Shortcut {
        name: "Ctrl+Alt+Space",
        modifiers: MOD_CONTROL | MOD_ALT,
        key: VK_SPACE as u32,
    },
    Shortcut {
        name: "Ctrl+Alt+O",
        modifiers: MOD_CONTROL | MOD_ALT,
        key: b'O' as u32,
    },
];

#[derive(Clone, Copy, Default)]
struct Binding {
    id: i32,
    name: &'static str,
    error: &'static str,
}

impl Binding {
    // Claim a replacement using a spare ID before releasing the old key.
    // A failed reassignment must leave the current shortcut functional.
    fn choose(
        &mut self,
        keys: &[Shortcut],
        mut register: impl FnMut(i32, Shortcut) -> bool,
        mut release: impl FnMut(i32),
    ) {
        self.error = "";
        let id = if self.id == 1 { 2 } else { 1 };
        for &key in keys {
            if key.name == self.name {
                return;
            }
            if register(id, key) {
                if self.id != 0 {
                    release(self.id);
                }
                self.id = id;
                self.name = key.name;
                return;
            }
        }
        if keys.is_empty() {
            if self.id != 0 {
                release(self.id);
            }
            *self = Self::default();
        } else {
            self.error = "全局快捷键被占用，可在系统托盘中更换。";
        }
    }
}

struct Tray {
    hwnd: isize,
    worker: thread::JoinHandle<()>,
}

static TRAY: Mutex<Option<Tray>> = Mutex::new(None);
static STATUS: Mutex<(bool, String, String)> = Mutex::new((false, String::new(), String::new()));
static EXISTING: AtomicBool = AtomicBool::new(false);
static TASKBAR_CREATED: OnceLock<u32> = OnceLock::new();
const TRAY_MESSAGE: u32 = WM_APP + 17;
const STOP: u32 = WM_APP + 18;
const ACTIVATE: u32 = WM_APP + 19;
const NIN_KEYSELECT: u32 = NIN_SELECT + 1;

thread_local! {
    static EVENTS: OnceCell<Sender<Event>> = const { OnceCell::new() };
    static KEY: Cell<Binding> = const { Cell::new(Binding { id: 0, name: "", error: "" }) };
    static MENU_OPEN: Cell<bool> = const { Cell::new(false) };
    static TEST: Cell<bool> = const { Cell::new(false) };
}

fn emit(event: Event) {
    EVENTS.with(|events| {
        if let Some(tx) = events.get() {
            let _ = tx.send(event);
            crate::wake();
        }
    });
}

pub fn status() -> (bool, String, String) {
    STATUS.lock().unwrap_or_else(|e| e.into_inner()).clone()
}

pub fn existing() -> bool {
    EXISTING.load(Ordering::Acquire)
}

fn publish(available: bool, binding: Binding) {
    let mut problem = binding.error.to_owned();
    if !available {
        problem = format!("系统托盘不可用 {problem}").trim().to_owned();
    }
    *STATUS.lock().unwrap_or_else(|e| e.into_inner()) = (available, binding.name.into(), problem);
    emit(Event::Status(binding.name.into()));
}

enum Started {
    Ready(isize),
    Existing,
}

pub fn tray(tx: Sender<Event>, port: u16) -> bool {
    let activate = !std::env::args_os().any(|a| a == "--tray");
    let mut slot = TRAY.lock().unwrap_or_else(|e| e.into_inner());
    EXISTING.store(false, Ordering::Release);
    if let Some(tray) = slot.as_ref() {
        EXISTING.store(true, Ordering::Release);
        if activate {
            unsafe {
                PostMessageW(tray.hwnd as HWND, ACTIVATE, 0, 0);
            }
        }
        return false;
    }
    let (ready, result) = mpsc::sync_channel(1);
    let worker = thread::spawn(move || unsafe { pump(tx, port, activate, ready) });
    match result.recv() {
        Ok(Started::Ready(hwnd)) => {
            *slot = Some(Tray { hwnd, worker });
            true
        }
        result => {
            let _ = worker.join();
            if result.is_ok() {
                EXISTING.store(true, Ordering::Release);
            } else {
                *STATUS.lock().unwrap_or_else(|e| e.into_inner()) =
                    (false, String::new(), "无法创建 Orbit 托盘窗口".into());
            }
            false
        }
    }
}

pub fn stop_tray() {
    let tray = TRAY.lock().unwrap_or_else(|e| e.into_inner()).take();
    if let Some(tray) = tray {
        unsafe {
            let hwnd = tray.hwnd as HWND;
            PostMessageW(hwnd, WM_CANCELMODE, 0, 0);
            PostMessageW(hwnd, STOP, 0, 0);
        }
        let _ = tray.worker.join();
    }
    *SERVICES.lock().unwrap_or_else(|e| e.into_inner()) = None;
}

/// Apply DWM preferences once to the new eframe surface. Windows handles
/// maximized and snapped states. On older systems, install a resize-aware
/// region only on this specific undecorated window.
pub fn style_window(cc: &eframe::CreationContext<'_>) {
    let Ok(handle) = cc.window_handle() else {
        return;
    };
    let RawWindowHandle::Win32(window) = handle.as_raw() else {
        return;
    };
    let hwnd = window.hwnd.get() as HWND;
    unsafe {
        let set = |key: i32, value: i32| {
            DwmSetWindowAttribute(
                hwnd,
                key as u32,
                (&value as *const i32).cast(),
                size_of::<i32>() as u32,
            )
        };
        set(DWMWA_USE_IMMERSIVE_DARK_MODE, 1);
        if set(DWMWA_WINDOW_CORNER_PREFERENCE, DWMWCP_ROUND) >= 0 {
            set(DWMWA_BORDER_COLOR, color(0x34374a) as i32);
        } else if SetWindowSubclass(hwnd, Some(corner_proc), 1, 0) != 0 {
            update_region(hwnd);
        }
    }
}

unsafe extern "system" fn corner_proc(
    hwnd: HWND,
    msg: u32,
    w: WPARAM,
    l: LPARAM,
    id: usize,
    _: usize,
) -> LRESULT {
    if msg == WM_NCDESTROY {
        RemoveWindowSubclass(hwnd, Some(corner_proc), id);
    }
    let result = DefSubclassProc(hwnd, msg, w, l);
    if (msg == WM_SIZE && w != SIZE_MINIMIZED as usize) || msg == WM_DPICHANGED {
        update_region(hwnd);
    }
    result
}

unsafe fn update_region(hwnd: HWND) {
    // SetWindowRgn may deliver more sizing messages synchronously.
    thread_local! { static BUSY: Cell<bool> = const { Cell::new(false) }; }
    if BUSY.replace(true) {
        return;
    }
    let mut r: RECT = zeroed();
    if IsZoomed(hwnd) != 0 {
        SetWindowRgn(hwnd, null_mut(), 1);
    } else if IsIconic(hwnd) == 0 && GetWindowRect(hwnd, &mut r) != 0 {
        let diameter = scale(18, GetDpiForWindow(hwnd));
        let region = CreateRoundRectRgn(
            0,
            0,
            r.right - r.left + 1,
            r.bottom - r.top + 1,
            diameter,
            diameter,
        );
        // The OS only takes ownership on success.
        if !region.is_null() && SetWindowRgn(hwnd, region, 1) == 0 {
            DeleteObject(region);
        }
    }
    BUSY.set(false);
}

const fn color(rgb: u32) -> COLORREF {
    ((rgb & 0xff) << 16) | (rgb & 0xff00) | (rgb >> 16)
}
fn scale(n: i32, dpi: u32) -> i32 {
    (n * dpi.clamp(72, 768) as i32 + 48) / 96
}

// Winit queues this private message when a run-and-return window is dropped.
// Drain only destruction messages on this thread, leaving other windows alone.
pub fn finish_window() {
    unsafe {
        let id = RegisterWindowMessageW(w!("Winit::DestroyMsg"));
        if id != 0 {
            let mut msg: MSG = zeroed();
            while PeekMessageW(&mut msg, null_mut(), id, id, PM_REMOVE) != 0 {
                DispatchMessageW(&msg);
            }
        }
    }
}

struct Signal(HANDLE);
impl Drop for Signal {
    fn drop(&mut self) {
        if !self.0.is_null() {
            unsafe {
                CloseHandle(self.0);
            }
        }
    }
}

struct Apartment(bool);
impl Drop for Apartment {
    fn drop(&mut self) {
        if self.0 {
            unsafe {
                CoUninitialize();
            }
        }
    }
}

// Wait on activation and window messages in a single thread. No polling or
// global keyboard hook. A hidden top-level window receives TaskbarCreated too.
unsafe fn pump(tx: Sender<Event>, port: u16, activate: bool, ready: SyncSender<Started>) {
    let name = wide(&format!(r"Local\Orbit.Native.Activate.{port}"));
    SetLastError(ERROR_SUCCESS);
    let signal = Signal(CreateEventW(null(), 0, 0, name.as_ptr()));
    let last = GetLastError();
    if signal.0.is_null() {
        return;
    }
    if last == ERROR_ALREADY_EXISTS {
        if activate {
            SetEvent(signal.0);
        }
        let _ = ready.send(Started::Existing);
        return;
    }
    SetThreadDpiAwarenessContext(DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2);
    let _com = Apartment(CoInitializeEx(null(), COINIT_APARTMENTTHREADED as u32) >= 0);
    EVENTS.with(|slot| {
        let _ = slot.set(tx);
    });
    TEST.set(std::env::var_os("ORBIT_DESKTOP_TEST").is_some_and(|v| v == "1"));
    TASKBAR_CREATED.get_or_init(|| RegisterWindowMessageW(w!("TaskbarCreated")));
    let module = GetModuleHandleW(null());
    let class_name = wide(&format!("Orbit.Native.Tray.{port}"));
    let class = WNDCLASSW {
        lpfnWndProc: Some(tray_proc),
        hInstance: module,
        lpszClassName: class_name.as_ptr(),
        ..zeroed()
    };
    if RegisterClassW(&class) == 0 {
        return;
    }
    let hwnd = CreateWindowExW(
        WS_EX_TOOLWINDOW,
        class.lpszClassName,
        w!("Orbit"),
        WS_POPUP,
        0,
        0,
        0,
        0,
        null_mut(),
        null_mut(),
        module,
        null(),
    );
    if !hwnd.is_null() {
        bind(hwnd, &KEYS);
        install(hwnd);
        if ready.send(Started::Ready(hwnd as isize)).is_ok() {
            let mut msg: MSG = zeroed();
            'outer: loop {
                match MsgWaitForMultipleObjectsEx(
                    1,
                    &signal.0,
                    INFINITE,
                    QS_ALLINPUT,
                    MWMO_INPUTAVAILABLE,
                ) {
                    WAIT_OBJECT_0 => emit(Event::Show),
                    1 => {
                        while PeekMessageW(&mut msg, null_mut(), 0, 0, PM_REMOVE) != 0 {
                            if msg.message == WM_QUIT {
                                break 'outer;
                            }
                            TranslateMessage(&msg);
                            DispatchMessageW(&msg);
                        }
                    }
                    _ => {
                        emit(Event::Exit);
                        break;
                    }
                }
            }
        }
        bind(hwnd, &[]);
        Shell_NotifyIconW(NIM_DELETE, &identity(hwnd));
        DestroyWindow(hwnd);
        *STATUS.lock().unwrap_or_else(|e| e.into_inner()) = (false, String::new(), String::new());
    }
    UnregisterClassW(class.lpszClassName, module);
}

unsafe fn bind(hwnd: HWND, options: &[Shortcut]) {
    if TEST.get() {
        return;
    }
    let mut key = KEY.get();
    key.choose(
        options,
        |id, k| RegisterHotKey(hwnd, id, k.modifiers | MOD_NOREPEAT, k.key) != 0,
        |id| {
            UnregisterHotKey(hwnd, id);
        },
    );
    KEY.set(key);
}

unsafe fn identity(hwnd: HWND) -> NOTIFYICONDATAW {
    let mut item: NOTIFYICONDATAW = zeroed();
    item.cbSize = size_of::<NOTIFYICONDATAW>() as u32;
    item.hWnd = hwnd;
    item.uID = 1;
    item
}

fn tip<const N: usize>(text: &str) -> [u16; N] {
    let mut buffer = [0; N];
    for (slot, c) in buffer
        .iter_mut()
        .take(N.saturating_sub(1))
        .zip(text.encode_utf16())
    {
        *slot = c;
    }
    buffer
}

unsafe fn install(hwnd: HWND) {
    let mut icon = identity(hwnd);
    let key = KEY.get();
    icon.uFlags = NIF_MESSAGE | NIF_TIP | NIF_ICON | NIF_SHOWTIP;
    icon.uCallbackMessage = TRAY_MESSAGE;
    icon.hIcon = LoadIconW(GetModuleHandleW(null()), 1usize as *const u16);
    if icon.hIcon.is_null() {
        icon.hIcon = LoadIconW(null_mut(), IDI_APPLICATION);
    }
    icon.szTip = if key.name.is_empty() {
        tip("Orbit · 本机服务")
    } else {
        tip(&format!("Orbit · 本机服务 · {}", key.name))
    };
    let ok = Shell_NotifyIconW(NIM_ADD, &icon) != 0 || Shell_NotifyIconW(NIM_MODIFY, &icon) != 0;
    if ok {
        icon.Anonymous.uVersion = NOTIFYICON_VERSION_4;
        Shell_NotifyIconW(NIM_SETVERSION, &icon);
    }
    publish(ok, key);
}

unsafe fn hint(hwnd: HWND, message: &str) {
    let mut data = identity(hwnd);
    data.uFlags = NIF_INFO;
    data.szInfoTitle = tip("Orbit");
    data.szInfo = tip(message);
    Shell_NotifyIconW(NIM_MODIFY, &data);
}

unsafe extern "system" fn tray_proc(hwnd: HWND, msg: u32, w: WPARAM, l: LPARAM) -> LRESULT {
    match msg {
        WM_MEASUREITEM | WM_DRAWITEM if w == 0 && MENU_OPEN.get() => {
            let handled = MENU.with(|slot| {
                slot.try_borrow()
                    .ok()
                    .is_some_and(|style| style.as_ref().is_some_and(|s| s.message(msg, l)))
            });
            if handled {
                return 1;
            }
            return DefWindowProcW(hwnd, msg, w, l);
        }
        TRAY_MESSAGE => match l as u32 & 0xffff {
            WM_LBUTTONUP | NIN_SELECT | NIN_KEYSELECT => emit(Event::Show),
            WM_RBUTTONUP | WM_CONTEXTMENU => {
                if !MENU_OPEN.replace(true) {
                    popup(hwnd);
                    MENU_OPEN.set(false);
                }
            }
            _ => {}
        },
        WM_HOTKEY if w != 0 && w == KEY.get().id as usize => emit(Event::Palette),
        STOP => PostQuitMessage(0),
        ACTIVATE => emit(Event::Show),
        WM_CLOSE => emit(Event::Exit),
        WM_ENDSESSION if w != 0 => emit(Event::Exit),
        m if m != 0 && TASKBAR_CREATED.get() == Some(&m) => install(hwnd),
        _ => return DefWindowProcW(hwnd, msg, w, l),
    }
    0
}

unsafe fn copy_address(hwnd: HWND, address: &str) -> bool {
    const CF_UNICODETEXT: u32 = 13;
    let text = wide(address);
    let mem = GlobalAlloc(GMEM_MOVEABLE, text.len() * size_of::<u16>());
    if mem.is_null() {
        return false;
    }
    let dest = GlobalLock(mem);
    if !dest.is_null() {
        std::ptr::copy_nonoverlapping(text.as_ptr(), dest.cast::<u16>(), text.len());
        GlobalUnlock(mem);
        if OpenClipboard(hwnd) != 0 {
            let success = EmptyClipboard() != 0 && !SetClipboardData(CF_UNICODETEXT, mem).is_null();
            CloseClipboard();
            if success {
                // Ownership transfers to Windows on a successful SetClipboardData.
                return true;
            }
        }
    }
    GlobalFree(mem);
    false
}

enum Action<'a> {
    Event(Event),
    Open(&'a str),
    Copy(&'a str),
    Key(&'a [Shortcut]),
}

// Retain native menu behavior (keyboard navigation, screen-reader captions,
// scrolling and focus). Only painting and row measurements are customized.
const PANEL: COLORREF = color(0x181a25);
const INK: COLORREF = color(0xeef0fd);
const SOFT: COLORREF = color(0xa5acc8);
const LILAC: COLORREF = color(0xb6a6ff);
const MINT: COLORREF = color(0x67ddc0);

#[derive(Clone, Copy)]
enum Mark {
    Brand,
    Symbol(&'static str),
    Port(Option<bool>),
    Heading,
    Divider,
    Choice(bool),
    Exit,
}

struct Row {
    title: Vec<u16>,
    aside: Vec<u16>,
    mark: Mark,
    submenu: bool,
}

impl Row {
    fn height(&self) -> i32 {
        match self.mark {
            Mark::Brand => 46,
            Mark::Divider => 11,
            Mark::Heading => 29,
            Mark::Port(_) => 30,
            _ => 35,
        }
    }
}

struct MenuStyle {
    dpi: u32,
    panel: HBRUSH,
    regular: HFONT,
    bold: HFONT,
    secondary: HFONT,
    symbols: HFONT,
    rows: Vec<Row>,
}

impl Drop for MenuStyle {
    fn drop(&mut self) {
        for handle in [
            self.panel,
            self.regular,
            self.bold,
            self.secondary,
            self.symbols,
        ] {
            if !handle.is_null() {
                unsafe {
                    DeleteObject(handle);
                }
            }
        }
    }
}

thread_local! {
    // itemData is a checked index, never a pointer into a resizable list.
    static MENU: RefCell<Option<MenuStyle>> = const { RefCell::new(None) };
}

impl MenuStyle {
    unsafe fn new(anchor: POINT) -> Option<Self> {
        let mut contrast: HIGHCONTRASTW = zeroed();
        contrast.cbSize = size_of::<HIGHCONTRASTW>() as u32;
        if SystemParametersInfoW(
            SPI_GETHIGHCONTRAST,
            contrast.cbSize,
            (&mut contrast as *mut HIGHCONTRASTW).cast(),
            0,
        ) != 0
            && contrast.dwFlags & HCF_HIGHCONTRASTON != 0
        {
            return None;
        }
        let monitor = MonitorFromPoint(anchor, MONITOR_DEFAULTTONEAREST);
        let (mut dpi, mut y) = (96, 96);
        if GetDpiForMonitor(monitor, MDT_EFFECTIVE_DPI, &mut dpi, &mut y) < 0 {
            dpi = 96;
        }
        let font = |size, weight, family| {
            CreateFontW(
                -scale(size, dpi),
                0,
                0,
                0,
                weight,
                0,
                0,
                0,
                DEFAULT_CHARSET as u32,
                0,
                0,
                CLEARTYPE_QUALITY as u32,
                0,
                family,
            )
        };
        let ui = w!("Microsoft YaHei UI");
        let style = Self {
            dpi,
            panel: CreateSolidBrush(PANEL),
            regular: font(14, 400, ui),
            bold: font(15, 600, ui),
            secondary: font(12, 400, ui),
            symbols: font(15, 400, w!("Segoe MDL2 Assets")),
            rows: Vec::new(),
        };
        if [
            style.panel,
            style.regular,
            style.bold,
            style.secondary,
            style.symbols,
        ]
        .iter()
        .any(|h| h.is_null())
        {
            return None;
        }
        Some(style)
    }

    unsafe fn decorate(&self, menu: HMENU) -> bool {
        let info = MENUINFO {
            cbSize: size_of::<MENUINFO>() as u32,
            fMask: MIM_BACKGROUND | MIM_STYLE,
            dwStyle: MNS_NOCHECK,
            hbrBack: self.panel,
            ..zeroed()
        };
        SetMenuInfo(menu, &info) != 0
    }

    unsafe fn attach(&mut self, menu: HMENU, row: Row) {
        let last = GetMenuItemCount(menu) - 1;
        if last < 0 {
            return;
        }
        let info = MENUITEMINFOW {
            cbSize: size_of::<MENUITEMINFOW>() as u32,
            fMask: MIIM_FTYPE | MIIM_DATA,
            fType: MFT_OWNERDRAW,
            dwItemData: self.rows.len() + 1,
            ..zeroed()
        };
        if SetMenuItemInfoW(menu, last as u32, 1, &info) != 0 {
            self.rows.push(row);
        }
    }

    unsafe fn message(&self, msg: u32, l: LPARAM) -> bool {
        if l == 0 {
            return false;
        }
        if msg == WM_MEASUREITEM {
            let measure = &mut *(l as *mut MEASUREITEMSTRUCT);
            if measure.CtlType != ODT_MENU {
                return false;
            }
            if let Some(row) = self.rows.get(measure.itemData.wrapping_sub(1)) {
                let width = if matches!(row.mark, Mark::Choice(_)) {
                    168
                } else {
                    296
                };
                measure.itemWidth = scale(width, self.dpi) as u32;
                measure.itemHeight = scale(row.height(), self.dpi) as u32;
                return true;
            }
        } else if msg == WM_DRAWITEM {
            let item = &*(l as *const DRAWITEMSTRUCT);
            if item.CtlType != ODT_MENU || item.hDC.is_null() {
                return false;
            }
            if let Some(row) = self.rows.get(item.itemData.wrapping_sub(1)) {
                self.draw(item, row);
                return true;
            }
        }
        false
    }

    unsafe fn draw(&self, item: &DRAWITEMSTRUCT, row: &Row) {
        let dc = item.hDC;
        let saved = SaveDC(dc);
        if saved == 0 {
            return;
        }
        let r = item.rcItem;
        let px = |n| scale(n, self.dpi);
        let x = r.left;
        let end = r.right;
        let cy = (r.top + r.bottom) / 2;
        let cx = x + px(23);
        let active = item.itemState & (ODS_SELECTED | ODS_FOCUS) != 0;
        let brush = GetStockObject(DC_BRUSH);
        FillRect(dc, &r, self.panel);
        SelectObject(dc, GetStockObject(NULL_PEN));
        SelectObject(dc, brush);
        SetBkMode(dc, TRANSPARENT as i32);
        if matches!(row.mark, Mark::Divider) {
            SetDCBrushColor(dc, color(0x323548));
            let line = RECT {
                left: x + px(13),
                right: end - px(13),
                top: cy,
                bottom: cy + px(1).max(1),
            };
            FillRect(dc, &line, brush);
            RestoreDC(dc, saved);
            return;
        }
        if active && !matches!(row.mark, Mark::Heading) {
            SetDCBrushColor(
                dc,
                if matches!(row.mark, Mark::Exit) {
                    color(0x472a3a)
                } else {
                    color(0x343052)
                },
            );
            RoundRect(
                dc,
                x + px(5),
                r.top + px(1),
                end - px(5),
                r.bottom - px(1),
                px(14),
                px(14),
            );
        }
        let draw = |value: &[u16], font: HFONT, color: COLORREF, left: i32, right: i32, align| {
            let mut bounds = RECT { left, right, ..r };
            SelectObject(dc, font);
            SetTextColor(dc, color);
            DrawTextW(
                dc,
                value.as_ptr(),
                -1,
                &mut bounds,
                DT_SINGLELINE | DT_VCENTER | DT_NOPREFIX | DT_END_ELLIPSIS | align,
            );
        };
        let symbol = |text: &str, tint| {
            draw(
                &wide(text),
                self.symbols,
                tint,
                x + px(10),
                x + px(36),
                DT_CENTER,
            );
        };
        let mut title_color = if active { INK } else { color(0xd3d8ed) };
        let mut font = self.regular;
        let mut left = x + px(43);
        let mut right = end - px(17);
        match row.mark {
            Mark::Brand => {
                let icon = LoadIconW(GetModuleHandleW(null()), 1usize as *const u16);
                let size = px(24);
                DrawIconEx(
                    dc,
                    cx - size / 2,
                    cy - size / 2,
                    icon,
                    size,
                    size,
                    0,
                    null_mut(),
                    DI_NORMAL,
                );
                font = self.bold;
                title_color = INK;
            }
            Mark::Symbol(text) => symbol(text, if active { LILAC } else { SOFT }),
            Mark::Exit => {
                title_color = color(0xf2adbb);
                symbol("\u{e7e8}", title_color);
            }
            Mark::Heading => {
                font = self.secondary;
                left = x + px(16);
                title_color = LILAC;
            }
            Mark::Choice(checked) => {
                if checked {
                    symbol("\u{e73e}", MINT);
                    title_color = MINT;
                }
            }
            Mark::Port(listening) => {
                let tint = match listening {
                    Some(true) => MINT,
                    Some(false) => color(0x858ba3),
                    None => color(0xfab57f),
                };
                let outer = px(4);
                SetDCBrushColor(dc, tint);
                Ellipse(dc, cx - outer, cy - outer, cx + outer, cy + outer);
                if listening != Some(true) {
                    let inner = px(2);
                    SetDCBrushColor(dc, if active { color(0x343052) } else { PANEL });
                    Ellipse(dc, cx - inner, cy - inner, cx + inner, cy + inner);
                }
            }
            Mark::Divider => {}
        }
        if row.submenu {
            // Windows adds its own edge arrow; leave the far edge unobstructed.
            right -= px(12);
        }
        if row.aside.len() > 1 {
            let width = if matches!(row.mark, Mark::Port(_)) {
                88
            } else {
                118
            };
            draw(
                &row.aside,
                self.secondary,
                if active { LILAC } else { SOFT },
                right - px(width),
                right,
                DT_RIGHT,
            );
            right -= px(width + 5);
        }
        draw(&row.title, font, title_color, left, right, DT_LEFT);
        RestoreDC(dc, saved);
    }
}

struct Menu<'a> {
    root: HMENU,
    style: Option<MenuStyle>,
    actions: Vec<Action<'a>>,
}

impl<'a> Menu<'a> {
    unsafe fn new(anchor: POINT) -> Option<Self> {
        let root = CreatePopupMenu();
        if root.is_null() {
            return None;
        }
        let style = MenuStyle::new(anchor).filter(|s| s.decorate(root));
        Some(Self {
            root,
            style,
            actions: Vec::new(),
        })
    }

    unsafe fn add(
        &mut self,
        menu: HMENU,
        label: &str,
        aside: &str,
        mark: Mark,
        flags: u32,
        id: usize,
    ) -> bool {
        if menu.is_null() {
            return false;
        }
        let caption = if aside.is_empty() {
            label.to_owned()
        } else {
            format!("{label}\t{aside}")
        };
        if AppendMenuW(menu, flags, id, wide(&caption).as_ptr()) == 0 {
            return false;
        }
        if let Some(style) = &mut self.style {
            style.attach(
                menu,
                Row {
                    title: wide(&label.replace("&&", "&")),
                    aside: wide(aside),
                    mark,
                    submenu: flags & MF_POPUP != 0,
                },
            );
        }
        true
    }

    unsafe fn command(
        &mut self,
        menu: HMENU,
        title: &str,
        aside: &str,
        mark: Mark,
        action: Action<'a>,
    ) {
        let flags = if matches!(mark, Mark::Choice(true)) {
            MF_CHECKED
        } else {
            MF_STRING
        };
        if self.add(menu, title, aside, mark, flags, self.actions.len() + 1) {
            self.actions.push(action);
        }
    }

    unsafe fn divider(&mut self) {
        if self.style.is_some() {
            self.add(self.root, "", "", Mark::Divider, MF_DISABLED | MF_GRAYED, 0);
        } else {
            AppendMenuW(self.root, MF_SEPARATOR, 0, null());
        }
    }

    unsafe fn submenu(&mut self, title: &str, icon: &'static str) -> HMENU {
        let menu = CreatePopupMenu();
        if !menu.is_null() {
            if !self.add(
                self.root,
                title,
                "",
                Mark::Symbol(icon),
                MF_POPUP,
                menu as usize,
            ) {
                DestroyMenu(menu);
                return null_mut();
            }
            if let Some(style) = &self.style {
                style.decorate(menu);
            }
        }
        menu
    }

    unsafe fn show(mut self, hwnd: HWND, anchor: POINT) -> Option<Action<'a>> {
        MENU.with(|slot| {
            *slot.borrow_mut() = self.style.take();
        });
        SetForegroundWindow(hwnd);
        let choice = TrackPopupMenu(
            self.root,
            TPM_RETURNCMD | TPM_RIGHTBUTTON | TPM_NONOTIFY,
            anchor.x,
            anchor.y,
            0,
            hwnd,
            null(),
        );
        PostMessageW(hwnd, WM_NULL, 0, 0);
        DestroyMenu(self.root); // also frees the two attached submenus
        MENU.with(|slot| {
            slot.borrow_mut().take();
        });
        self.actions
            .into_iter()
            .nth((choice as usize).wrapping_sub(1))
    }
}

unsafe fn popup(hwnd: HWND) {
    let mut pos: POINT = zeroed();
    if GetCursorPos(&mut pos) == 0 {
        return;
    }
    let Some(mut menu) = Menu::new(pos) else {
        return;
    };
    let state = SERVICES.lock().unwrap_or_else(|e| e.into_inner()).clone();
    let key = KEY.get();
    let root = menu.root;
    menu.command(
        root,
        "打开 Orbit",
        "",
        Mark::Brand,
        Action::Event(Event::Show),
    );
    menu.command(
        root,
        "快速启动器",
        key.name,
        Mark::Symbol("\u{e721}"),
        Action::Event(Event::Palette),
    );
    menu.command(
        root,
        "在浏览器中打开",
        "",
        Mark::Symbol("\u{e774}"),
        Action::Event(Event::Web),
    );
    if let Some(snapshot) = state.as_deref().filter(|s| !s.entries.is_empty()) {
        let total = snapshot.entries.len();
        let online = snapshot.entries.iter().filter(|s| s.online).count();
        let status = if snapshot.unknown {
            "状态暂不可用".to_owned()
        } else {
            format!("{online} / {total} 监听中")
        };
        menu.divider();
        menu.add(
            root,
            "本机服务",
            &status,
            Mark::Heading,
            MF_DISABLED | MF_GRAYED,
            0,
        );
        for s in snapshot.entries.iter().take(12) {
            let listening = (!snapshot.unknown).then_some(s.online);
            let (verb, action) = if s.copy_only {
                ("复制", Action::Copy(s.address.as_str()))
            } else {
                ("打开", Action::Open(s.address.as_str()))
            };
            let (name, port) = s.title.rsplit_once("  ·  ").unwrap_or((&s.title, ""));
            let aside = format!("{port}   {verb}");
            if menu.style.is_some() {
                menu.command(root, name, &aside, Mark::Port(listening), action);
            } else {
                let mark = match listening {
                    Some(true) => "●",
                    Some(false) => "○",
                    None => "?",
                };
                menu.command(
                    root,
                    &format!("{mark}  {name}"),
                    &aside,
                    Mark::Port(listening),
                    action,
                );
            }
        }
        if total > 12 {
            menu.command(
                root,
                "查看全部服务…",
                "",
                Mark::Symbol("\u{e71d}"),
                Action::Event(Event::Show),
            );
        }
        let copy = menu.submenu("复制本机地址", "\u{e8c8}");
        for s in &snapshot.entries {
            let (name, port) = s.title.rsplit_once("  ·  ").unwrap_or((&s.title, ""));
            menu.command(
                copy,
                name,
                port,
                Mark::Port((!snapshot.unknown).then_some(s.online)),
                Action::Copy(&s.address),
            );
        }
    }
    menu.divider();
    let keys = menu.submenu("全局快捷键", "\u{e765}");
    for k in &KEYS {
        menu.command(
            keys,
            k.name,
            "",
            Mark::Choice(k.name == key.name),
            Action::Key(std::slice::from_ref(k)),
        );
    }
    menu.command(
        keys,
        "本次关闭",
        "",
        Mark::Choice(key.name.is_empty()),
        Action::Key(&[]),
    );
    menu.command(
        root,
        "退出 Orbit 客户端",
        "",
        Mark::Exit,
        Action::Event(Event::Exit),
    );
    match menu.show(hwnd, pos) {
        Some(Action::Event(event)) => emit(event),
        Some(Action::Open(url)) => open(url),
        Some(Action::Copy(addr)) => {
            if !copy_address(hwnd, addr) {
                hint(hwnd, "暂时无法写入剪贴板，请重试。");
            }
        }
        Some(Action::Key(options)) => {
            bind(hwnd, options);
            install(hwnd);
            let error = KEY.get().error;
            if !error.is_empty() {
                hint(hwnd, error);
            }
        }
        None => {
            Shell_NotifyIconW(NIM_SETFOCUS, &identity(hwnd));
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use serde_json::json;

    // Tests use only isolated in-memory fixtures, never a live window, keyboard
    // registration, clipboard, browser, or system tray.
    #[test]
    fn menu_dimensions_scale_without_changing_the_palette() {
        assert_eq!(scale(30, 96), 30);
        assert_eq!(scale(30, 144), 45);
        assert_eq!(scale(30, 192), 60);
        assert_eq!(color(0x181a25), 0x251a18);
    }

    #[test]
    fn menu_paints_to_an_offscreen_bitmap() {
        unsafe {
            let Some(mut style) = MenuStyle::new(POINT { x: 0, y: 0 }) else {
                // The standard menu is intentionally used in high-contrast mode.
                return;
            };
            let root = CreatePopupMenu();
            assert!(!root.is_null());
            assert!(style.decorate(root));
            assert_ne!(AppendMenuW(root, MF_STRING, 1, w!("Example")), 0);
            style.attach(
                root,
                Row {
                    title: wide("Example"),
                    aside: wide("12345"),
                    mark: Mark::Port(Some(true)),
                    submenu: false,
                },
            );
            let mut info: MENUITEMINFOW = zeroed();
            info.cbSize = size_of::<MENUITEMINFOW>() as u32;
            info.fMask = MIIM_DATA | MIIM_FTYPE;
            assert_ne!(GetMenuItemInfoW(root, 0, 1, &mut info), 0);
            assert_ne!(info.fType & MFT_OWNERDRAW, 0);
            assert_eq!(info.dwItemData, 1);
            let mut measure: MEASUREITEMSTRUCT = zeroed();
            measure.CtlType = ODT_MENU;
            measure.itemData = info.dwItemData;
            assert!(style.message(
                WM_MEASUREITEM,
                (&mut measure as *mut MEASUREITEMSTRUCT) as LPARAM
            ));
            let (w, h) = (measure.itemWidth as i32, measure.itemHeight as i32);
            assert_eq!((w, h), (scale(296, style.dpi), scale(30, style.dpi)));
            let dc = CreateCompatibleDC(null_mut());
            assert!(!dc.is_null());
            let mut spec: BITMAPINFO = zeroed();
            spec.bmiHeader.biSize = size_of::<BITMAPINFOHEADER>() as u32;
            spec.bmiHeader.biWidth = w;
            spec.bmiHeader.biHeight = -h;
            spec.bmiHeader.biPlanes = 1;
            spec.bmiHeader.biBitCount = 32;
            let mut pixels = null_mut();
            let bitmap = CreateDIBSection(dc, &spec, DIB_RGB_COLORS, &mut pixels, null_mut(), 0);
            assert!(!bitmap.is_null());
            let old = SelectObject(dc, bitmap);
            let item = DRAWITEMSTRUCT {
                CtlType: ODT_MENU,
                hDC: dc,
                itemState: ODS_SELECTED,
                itemData: info.dwItemData,
                rcItem: RECT {
                    left: 0,
                    top: 0,
                    right: w,
                    bottom: h,
                },
                ..zeroed()
            };
            assert!(style.message(WM_DRAWITEM, (&item as *const DRAWITEMSTRUCT) as LPARAM));
            assert_eq!(GetPixel(dc, 0, 0), PANEL);
            assert_eq!(GetPixel(dc, scale(23, style.dpi), h / 2), MINT);
            assert_eq!(GetPixel(dc, w / 2, h / 2), color(0x343052));
            SelectObject(dc, old);
            DeleteObject(bitmap);
            DeleteDC(dc);
            DestroyMenu(root);
        }
    }

    #[test]
    fn key_fallback_and_disable() {
        for occupied in 0..=3 {
            let mut binding = Binding::default();
            let mut tries = 0;
            binding.choose(
                &KEYS,
                |_, _| {
                    tries += 1;
                    tries > occupied
                },
                |_| panic!("initial setup should not release any key"),
            );
            assert_eq!(tries, (occupied + 1).min(3));
            assert_eq!(binding.name, KEYS.get(occupied).map_or("", |k| k.name));
            assert_eq!(binding.error.is_empty(), occupied < 3);
        }
        let mut binding = Binding {
            id: 1,
            name: KEYS[0].name,
            error: "",
        };
        let mut released = vec![];
        binding.choose(&KEYS[1..2], |_, _| false, |id| released.push(id));
        assert_eq!(binding.name, "Alt+Space");
        assert!(!binding.error.is_empty() && released.is_empty());
        binding.choose(
            &KEYS[2..],
            |id, key| id == 2 && key.key == 79 && key.modifiers == 3,
            |id| released.push(id),
        );
        assert_eq!(binding.name, "Ctrl+Alt+O");
        assert_eq!(released, [1]);
        binding.choose(
            &[],
            |_, _| panic!("disable registered a hotkey"),
            |id| released.push(id),
        );
        assert_eq!(released, [1, 2]);
        assert_eq!(binding.id, 0);
        assert!(binding.name.is_empty());
    }

    #[test]
    fn service_links_are_local_and_labels_are_literal() {
        assert_eq!(
            service_address("http", 8080, "").as_deref(),
            Some("http://127.0.0.1:8080")
        );
        assert_eq!(
            service_address("https", 443, "/my home/?a=1&b=2#overview").as_deref(),
            Some("https://127.0.0.1:443/my%20home/?a=1&b=2#overview")
        );
        assert_eq!(
            service_address("tcp", 6379, "").as_deref(),
            Some("127.0.0.1:6379")
        );
        assert_eq!(menu_label("A&B\r\n\tC", 80), "A&&B   C  ·  80");
        for path in [
            "//outside",
            "/\\outside",
            "https://outside",
            "/bad%2",
            "/home\x00",
            "/query?x=\"",
        ] {
            assert!(service_address("http", 80, path).is_none());
        }
        assert!(service_address("file", 88, "/a").is_none());
        assert!(service_address("http", 0, "").is_none());
    }

    #[test]
    fn shell_only_accepts_http_and_https() {
        for path in [
            "ftp://network.invalid/",
            "file:///C:/",
            r"C:\windows\system32\cmd.exe",
            "javascript:alert()",
            "https://a.invalid@b.invalid",
            "http://",
            "http://:80/",
            "http:///bad",
            "http://127.0.0.1:0/",
            "http://example.invalid/\"\n",
        ] {
            assert!(web_url(path).is_none());
        }
        assert_eq!(
            web_url("https://host.example.ts.net/a b").as_deref(),
            Some("https://host.example.ts.net/a%20b")
        );
        assert!(web_url("http://127.0.0.1:9780/#smartclash").is_some());
    }

    #[test]
    fn tray_status_uses_only_snapshot_services_and_listener_ports() {
        let s = Snapshot::from_state(&json!({
            "ports": [{"port": 8080}, {"port": 3000}],
            "config": { "services": [
                {"name": "Hello", "port": 8080, "protocol": "http", "path": "/dashboard"},
                {"name": "TCP", "port": 6379, "protocol": "tcp"},
                {"name": "Invalid", "port": 65536, "protocol": "http"},
                {"name": "Bad", "port": 3000, "protocol": "file"}
            ]}
        }));
        assert_eq!(s.entries.len(), 2);
        assert!(s.entries[0].online && !s.entries[0].copy_only);
        assert_eq!(s.entries[0].address, "http://127.0.0.1:8080/dashboard");
        assert!(s.entries[1].copy_only && !s.entries[1].online);
    }
}
