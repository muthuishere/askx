#import <Cocoa/Cocoa.h>
static NSColor*C(int h,CGFloat a){return [NSColor colorWithSRGBRed:((h>>16)&255)/255. green:((h>>8)&255)/255. blue:(h&255)/255. alpha:a];}
static NSDictionary*at(NSFont*f,NSColor*c){NSMutableParagraphStyle*p=[NSMutableParagraphStyle new];p.alignment=NSTextAlignmentCenter;p.lineSpacing=2;return @{NSFontAttributeName:f,NSForegroundColorAttributeName:c,NSParagraphStyleAttributeName:p};}
static NSBezierPath*ball(CGFloat x,CGFloat y,CGFloat r){return [NSBezierPath bezierPathWithOvalInRect:NSMakeRect(x-r,y-r,2*r,2*r)];}
static NSTimeInterval t0;
@interface P:NSPanel @end
@implementation P -(BOOL)canBecomeKeyWindow{return YES;} @end
@interface Btn:NSButton @property int kind;@property BOOL hot; @end
@implementation Btn
-(BOOL)acceptsFirstMouse:(NSEvent*)e{return YES;}
-(void)updateTrackingAreas{[super updateTrackingAreas];for(NSTrackingArea*a in self.trackingAreas.copy)[self removeTrackingArea:a];[self addTrackingArea:[[NSTrackingArea alloc]initWithRect:self.bounds options:NSTrackingMouseEnteredAndExited|NSTrackingActiveAlways owner:self userInfo:nil]];}
-(void)mouseEntered:(NSEvent*)e{_hot=YES;self.needsDisplay=YES;}
-(void)mouseExited:(NSEvent*)e{_hot=NO;self.needsDisplay=YES;}
-(void)drawRect:(NSRect)r{CGFloat w=self.bounds.size.width;BOOL on=_hot||self.isHighlighted;
 [NSGraphicsContext saveGraphicsState];NSShadow*s=[NSShadow new];s.shadowColor=C(0,.3);s.shadowBlurRadius=6;s.shadowOffset=NSMakeSize(0,-2);[s set];
 [(_kind==2?C(on?0x444444:0x151515,1):_kind==1?C(on?0xffe3cc:0xfff1e4,1):C(on?0xe6e1d5:0xf3f0e8,1)) setFill];[ball(w/2,w/2,w/2-7) fill];[NSGraphicsContext restoreGraphicsState];
 NSDictionary*d=at([NSFont systemFontOfSize:13 weight:NSFontWeightBold],_kind==2?NSColor.whiteColor:_kind==1?C(0x9a3d00,1):C(0x151515,1));
 NSSize z=[self.title sizeWithAttributes:d];[self.title drawInRect:NSMakeRect(0,w/2-z.height/2,w,z.height) withAttributes:d];}
@end
@interface V:NSView @property NSString*shape,*title,*cmd; @end
@implementation V
-(BOOL)isFlipped{return YES;}
-(void)drawRect:(NSRect)r{BOOL moon=[_shape isEqual:@"moon"],cloud=[_shape isEqual:@"cloud"];
 NSBezierPath*p=[NSBezierPath bezierPath];p.windingRule=NSWindingRuleNonZero;
 if(moon)[p appendBezierPath:ball(230,152,134)];
 else if(cloud){CGFloat q[][3]={{112,152,68},{160,92,64},{240,74,62},{318,98,64},{356,160,62},{300,206,62},{220,216,64},{146,206,60},{230,150,90}};for(int i=0;i<9;i++)[p appendBezierPath:ball(q[i][0],q[i][1],q[i][2])];}
 else{[p moveToPoint:NSMakePoint(64,96)];[p curveToPoint:NSMakePoint(248,26) controlPoint1:NSMakePoint(96,24) controlPoint2:NSMakePoint(176,52)];[p curveToPoint:NSMakePoint(424,108) controlPoint1:NSMakePoint(334,-4) controlPoint2:NSMakePoint(420,22)];[p curveToPoint:NSMakePoint(330,262) controlPoint1:NSMakePoint(430,184) controlPoint2:NSMakePoint(404,250)];[p curveToPoint:NSMakePoint(120,256) controlPoint1:NSMakePoint(250,278) controlPoint2:NSMakePoint(196,290)];[p curveToPoint:NSMakePoint(64,96) controlPoint1:NSMakePoint(26,216) controlPoint2:NSMakePoint(26,160)];[p closePath];}
 [NSGraphicsContext saveGraphicsState];NSShadow*s=[NSShadow new];s.shadowColor=C(0,.3);s.shadowBlurRadius=14;s.shadowOffset=NSMakeSize(0,-4);[s set];[NSColor.whiteColor setFill];[p fill];[NSGraphicsContext restoreGraphicsState];
 CGFloat bx=moon?128:cloud?100:78,by=moon?56:cloud?70:62;[C(0x151515,1) setFill];[ball(bx,by,25) fill];
 NSDictionary*a=at([NSFont fontWithName:@"Didot-Bold" size:26]?:[NSFont boldSystemFontOfSize:24],NSColor.whiteColor);NSSize z=[@"A" sizeWithAttributes:a];[@"A" drawInRect:NSMakeRect(bx-25,by-z.height/2,50,z.height) withAttributes:a];
 CGFloat w=moon?210:250,x=(moon?230:cloud?234:240)-w/2;
 [_title drawInRect:NSMakeRect(x,84,w,44) withAttributes:at([NSFont boldSystemFontOfSize:16],C(0x151515,1))];
 [self.cmd drawInRect:NSMakeRect(x,moon?128:114,w,80) withAttributes:at([NSFont monospacedSystemFontOfSize:12.5 weight:NSFontWeightMedium],C(0x3b3833,1))];}
@end
@interface T:NSObject @end
@implementation T -(void)hit:(NSButton*)b{printf("pressed %s after %.1fs\n",b.identifier.UTF8String,NSDate.timeIntervalSinceReferenceDate-t0);fflush(stdout);exit(0);} @end
int main(int c,char**v){@autoreleasepool{NSApplication*a=NSApplication.sharedApplication;[a setActivationPolicy:NSApplicationActivationPolicyAccessory];
 NSRect s=NSScreen.screens.firstObject.visibleFrame;CGFloat W=460,H=340;NSString*sh=@(v[1]);
 P*p=[[P alloc]initWithContentRect:NSMakeRect(NSMaxX(s)-W-6,NSMaxY(s)-H-4,W,H) styleMask:NSWindowStyleMaskBorderless|NSWindowStyleMaskNonactivatingPanel backing:NSBackingStoreBuffered defer:NO];
 p.opaque=NO;p.backgroundColor=NSColor.clearColor;p.hasShadow=NO;p.level=NSStatusWindowLevel;p.hidesOnDeactivate=NO;p.appearance=[NSAppearance appearanceNamed:NSAppearanceNameAqua];p.collectionBehavior=NSWindowCollectionBehaviorCanJoinAllSpaces|NSWindowCollectionBehaviorFullScreenAuxiliary;
 V*q=[[V alloc]initWithFrame:NSMakeRect(0,0,W,H)];q.shape=sh;q.title=[sh isEqual:@"moon"]?@"askx-ops\nwants to run this":@"askx-ops wants to run this";q.cmd=@"docker image prune --force --filter until=48h";p.contentView=q;T*t=[T new];
 NSArray*n=@[@"Chat",@"Block",@"Allow\nonce"],*k=@[@"chat",@"block",@"allow"];BOOL moon=[sh isEqual:@"moon"];CGFloat X[]={moon?138:146,moon?222:226,moon?318:320},Y[]={moon?256:248,moon?284:264,moon?250:248},R[]={33,33,42};
 for(int i=0;i<3;i++){CGFloat r=R[i]+7;Btn*b=[[Btn alloc]initWithFrame:NSMakeRect(X[i]-r,Y[i]-r,2*r,2*r)];b.title=n[i];b.kind=i;b.bordered=NO;b.target=t;b.action=@selector(hit:);b.identifier=k[i];if(i==2)b.enabled=NO;[q addSubview:b];if(i==2)dispatch_after(dispatch_time(0,NSEC_PER_SEC),dispatch_get_main_queue(),^{b.enabled=YES;});}
 [p orderFrontRegardless];t0=NSDate.timeIntervalSinceReferenceDate;
 dispatch_after(dispatch_time(0,NSEC_PER_SEC/5),dispatch_get_main_queue(),^{NSBitmapImageRep*r=[q bitmapImageRepForCachingDisplayInRect:q.bounds];[q cacheDisplayInRect:q.bounds toBitmapImageRep:r];[[r representationUsingType:NSBitmapImageFileTypePNG properties:@{}] writeToFile:@(v[2]) atomically:YES];});
 dispatch_after(dispatch_time(0,12*NSEC_PER_SEC),dispatch_get_main_queue(),^{puts("no press");exit(0);});[a run];}}
