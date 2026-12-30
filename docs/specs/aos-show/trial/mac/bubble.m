#import <Cocoa/Cocoa.h>
#import <mach/mach.h>
// bubble TITLE COMMAND SECONDS [press allow|block|chat] [shot FILE]
#define C(h,al) [NSColor colorWithSRGBRed:((h>>16)&255)/255. green:((h>>8)&255)/255. blue:(h&255)/255. alpha:al]
static double mb(void){task_vm_info_data_t t;mach_msg_type_number_t n=TASK_VM_INFO_COUNT;task_info(mach_task_self(),TASK_VM_INFO,(task_info_t)&t,&n);return t.phys_footprint/1048576.;}
static NSDictionary*at(NSFont*f,NSColor*c){return @{NSFontAttributeName:f,NSForegroundColorAttributeName:c};}
static NSTimeInterval t0;
@interface P:NSPanel @end
@implementation P -(BOOL)canBecomeKeyWindow{return YES;} @end
@interface Btn:NSButton @property int kind;@property BOOL hot; @end
@implementation Btn
-(BOOL)acceptsFirstMouse:(NSEvent*)e{return YES;}
-(void)updateTrackingAreas{[super updateTrackingAreas];for(NSTrackingArea*a in self.trackingAreas.copy)[self removeTrackingArea:a];[self addTrackingArea:[[NSTrackingArea alloc]initWithRect:self.bounds options:NSTrackingMouseEnteredAndExited|NSTrackingActiveAlways owner:self userInfo:nil]];}
-(void)mouseEntered:(NSEvent*)e{_hot=YES;self.needsDisplay=YES;}
-(void)mouseExited:(NSEvent*)e{_hot=NO;self.needsDisplay=YES;}
-(void)drawRect:(NSRect)r{BOOL m=_kind==2;NSRect b=NSInsetRect(self.bounds,.5,.5);NSBezierPath*p=[NSBezierPath bezierPathWithRoundedRect:b xRadius:b.size.height/2 yRadius:b.size.height/2];
 BOOL on=_hot||self.isHighlighted;[(m?C(0x151515,on?.8:1):on?C(0xefece4,1):C(0xffffff,1)) setFill];[p fill];if(!m){[C(0xdfdbd3,1) setStroke];[p stroke];}
 NSDictionary*d=at([NSFont systemFontOfSize:13 weight:NSFontWeightSemibold],m?NSColor.whiteColor:_kind==1?C(0x9a3d00,1):C(0x151515,1));NSSize s=[self.title sizeWithAttributes:d];
 [self.title drawAtPoint:NSMakePoint(NSMidX(b)-s.width/2,NSMidY(b)-s.height/2) withAttributes:d];}
@end
@interface V:NSView @property NSString*title,*cmd;@property BOOL cut; @end
@implementation V
-(BOOL)isFlipped{return YES;}
-(void)drawRect:(NSRect)r{
 NSBezierPath*p=[NSBezierPath bezierPathWithRoundedRect:NSMakeRect(16,12,390,190) xRadius:18 yRadius:18];
 NSBezierPath*t=[NSBezierPath bezierPath];[t moveToPoint:NSMakePoint(404,152)];[t lineToPoint:NSMakePoint(423,175)];[t lineToPoint:NSMakePoint(404,176)];[t closePath];[p appendBezierPath:t];
 [NSGraphicsContext saveGraphicsState];NSShadow*s=[NSShadow new];s.shadowColor=C(0,.28);s.shadowBlurRadius=12;s.shadowOffset=NSMakeSize(0,-3);[s set];[NSColor.whiteColor setFill];[p fill];[NSGraphicsContext restoreGraphicsState];
 [C(0x151515,1) setFill];[[NSBezierPath bezierPathWithOvalInRect:NSMakeRect(427,157,38,38)] fill];
 NSDictionary*a=at([NSFont fontWithName:@"Didot-Bold" size:20]?:[NSFont boldSystemFontOfSize:19],NSColor.whiteColor);NSSize z=[@"A" sizeWithAttributes:a];[@"A" drawAtPoint:NSMakePoint(446-z.width/2,176-z.height/2) withAttributes:a];
 [_title drawInRect:NSMakeRect(34,26,354,22) withAttributes:at([NSFont boldSystemFontOfSize:15],C(0x151515,1))];
 NSBezierPath*q=[NSBezierPath bezierPathWithRoundedRect:NSMakeRect(34,54,354,74) xRadius:9 yRadius:9];[C(0xfaf8f4,1) setFill];[q fill];[C(0xdfdbd3,1) setStroke];[q stroke];
 [self.cmd drawWithRect:NSMakeRect(44,62,334,58) options:NSStringDrawingUsesLineFragmentOrigin|NSStringDrawingTruncatesLastVisibleLine attributes:at([NSFont monospacedSystemFontOfSize:12 weight:NSFontWeightRegular],C(0x151515,1))];
 [(_cut?@"Too long to show here. Open the chat to see all of it.":@"This command, one time.") drawAtPoint:NSMakePoint(35,134) withAttributes:at([NSFont systemFontOfSize:11],C(_cut?0x9a3d00:0x6b665f,1))];}
@end
@interface T:NSObject @end
@implementation T -(void)hit:(NSButton*)b{printf("answer %s after %.1fs\n",b.identifier.UTF8String,NSDate.timeIntervalSinceReferenceDate-t0);fflush(stdout);exit(0);} @end
int main(int c,char**v){@autoreleasepool{
 NSString*press=nil,*shot=nil;for(int i=4;i+1<c;i+=2){if(!strcmp(v[i],"press"))press=@(v[i+1]);else shot=@(v[i+1]);}
 NSApplication*a=NSApplication.sharedApplication;[a setActivationPolicy:NSApplicationActivationPolicyAccessory];
 NSRect s=NSScreen.screens.firstObject.visibleFrame;CGFloat W=480,H=220;
 P*p=[[P alloc]initWithContentRect:NSMakeRect(NSMaxX(s)-W-8,NSMaxY(s)-H-4,W,H) styleMask:NSWindowStyleMaskBorderless|NSWindowStyleMaskNonactivatingPanel backing:NSBackingStoreBuffered defer:NO];
 p.opaque=NO;p.backgroundColor=NSColor.clearColor;p.hasShadow=NO;p.level=NSStatusWindowLevel;p.hidesOnDeactivate=NO;p.appearance=[NSAppearance appearanceNamed:NSAppearanceNameAqua];
 p.collectionBehavior=NSWindowCollectionBehaviorCanJoinAllSpaces|NSWindowCollectionBehaviorFullScreenAuxiliary;
 V*q=[[V alloc]initWithFrame:NSMakeRect(0,0,W,H)];q.title=@(v[1]);q.cmd=@(v[2]);
 q.cut=[q.cmd boundingRectWithSize:NSMakeSize(334,1e5) options:NSStringDrawingUsesLineFragmentOrigin attributes:at([NSFont monospacedSystemFontOfSize:12 weight:NSFontWeightRegular],NSColor.blackColor)].size.height>58;
 p.contentView=q;T*t=[T new];NSArray*n=@[@"Chat",@"Block",@"Allow once"],*k=@[@"chat",@"block",@"allow"];CGFloat x[]={34,182,274},w[]={76,84,114};Btn*target=nil;
 for(int i=0;i<(q.cut?2:3);i++){Btn*b=[[Btn alloc]initWithFrame:NSMakeRect(i==1&&q.cut?304:x[i],158,w[i],32)];b.title=n[i];b.kind=i;b.bordered=NO;b.target=t;b.action=@selector(hit:);b.identifier=k[i];[q addSubview:b];if([k[i] isEqual:press])target=b;}
 [p orderFrontRegardless];t0=NSDate.timeIntervalSinceReferenceDate;
 dispatch_after(dispatch_time(0,1*NSEC_PER_SEC),dispatch_get_main_queue(),^{
  printf("footprint MB %.1f, allow offered: %s\n",mb(),q.cut?"no":"yes");fflush(stdout);
  if(shot){NSBitmapImageRep*r=[q bitmapImageRepForCachingDisplayInRect:q.bounds];[q cacheDisplayInRect:q.bounds toBitmapImageRep:r];[[r representationUsingType:NSBitmapImageFileTypePNG properties:@{}] writeToFile:shot atomically:YES];}
  if(target){NSPoint m=[target convertPoint:NSMakePoint(20,16) toView:nil];for(int u=0;u<2;u++)[a postEvent:[NSEvent mouseEventWithType:u?NSEventTypeLeftMouseUp:NSEventTypeLeftMouseDown location:m modifierFlags:0 timestamp:NSProcessInfo.processInfo.systemUptime windowNumber:p.windowNumber context:nil eventNumber:0 clickCount:1 pressure:1] atStart:NO];}});
 dispatch_after(dispatch_time(0,atoi(v[3])*NSEC_PER_SEC),dispatch_get_main_queue(),^{puts("answer timeout");exit(0);});
 [a run];}}
