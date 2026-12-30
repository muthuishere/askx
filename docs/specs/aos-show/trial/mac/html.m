#import <Cocoa/Cocoa.h>
#import <WebKit/WebKit.h>
@interface H:NSObject<WKScriptMessageHandler> @end
@implementation H -(void)userContentController:(WKUserContentController*)c didReceiveScriptMessage:(WKScriptMessage*)m{printf("answer %s\n",[m.body description].UTF8String);fflush(stdout);} @end
int main(int c,char**v){@autoreleasepool{NSApplication*a=NSApplication.sharedApplication;[a setActivationPolicy:NSApplicationActivationPolicyAccessory];
 NSRect s=NSScreen.screens.firstObject.visibleFrame;
 NSPanel*p=[[NSPanel alloc]initWithContentRect:NSMakeRect(NSMaxX(s)-420,NSMaxY(s)-220,400,200) styleMask:NSWindowStyleMaskBorderless|NSWindowStyleMaskNonactivatingPanel backing:NSBackingStoreBuffered defer:NO];p.level=NSStatusWindowLevel;p.opaque=NO;p.backgroundColor=NSColor.clearColor;
 WKWebViewConfiguration*g=[WKWebViewConfiguration new];g.websiteDataStore=[WKWebsiteDataStore nonPersistentDataStore];[g.userContentController addScriptMessageHandler:[H new] name:@"aos"];
 WKWebView*w=[[WKWebView alloc]initWithFrame:NSMakeRect(0,0,400,200) configuration:g];[w setValue:@NO forKey:@"drawsBackground"];p.contentView=w;
 [w loadHTMLString:@"<body style='margin:12px;font:15px system-ui;background:#fff;border-radius:18px;padding:18px'><b>Trial: HTML card, closes itself</b><p>Any HTML here.</p><button id=b onclick=\"webkit.messageHandlers.aos.postMessage('ok')\">OK</button><script>setTimeout(()=>b.click(),1000)</script>" baseURL:nil];
 [p orderFrontRegardless];dispatch_after(dispatch_time(0,7*NSEC_PER_SEC),dispatch_get_main_queue(),^{exit(0);});[a run];}}
