// The native Dynamic Island: one borderless panel that draws the islandView it is sent (island.go) and
// reports the pointer, the displays and the session back. It decides nothing about what is shown.
//
// The panel is as large as the largest island and transparent around the shape. The window server gives
// clicks on transparent pixels to what lies below, so only the black surface takes the pointer.
//
// Everything here runs on the main thread. The file is compiled without ARC, as the package's other
// Objective-C is.

#import <Cocoa/Cocoa.h>
#import <CoreText/CoreText.h>
#import <QuartzCore/QuartzCore.h>

#include "island_darwin.h"

// Implemented in Go (island_darwin.go).
extern void lcxIslandEvent(char *event);

// The shape: the room of the closed island beside a notch, the curve where it leaves the screen's edge.
static const CGFloat kEar = 8;
static const CGFloat kPadding = 12;
static const CGFloat kWingMin = 36;
static const CGFloat kWingMax = 104;
static const CGFloat kOpenWidth = 460;
static const CGFloat kNoticeWidth = 380;
static const CGFloat kHeaderSide = 140; // beside the notch, for a state in words
static const CGFloat kRowHeight = 48;
static const CGFloat kRowInset = 8;
static const CGFloat kButtonHeight = 26;
static const CGFloat kMoreHeight = 26;
static const CGFloat kMark = 14;
static const CGFloat kCanvasHeight = 440;
static const CGFloat kIdleWidth = 404;
static const CGFloat kFooterHeight = 40;
static CGImageRef brandMark; // main thread only; shared by all layers until stopIsland

// A critically damped spring that has arrived after about 0.3 s.
static const CGFloat kStiffness = 480;
static const CGFloat kDamping = 43.82;

static NSColor *hex(uint32_t rgb, CGFloat alpha) {
	return [NSColor colorWithSRGBRed:((rgb >> 16) & 0xff) / 255.0 green:((rgb >> 8) & 0xff) / 255.0 blue:(rgb & 0xff) / 255.0 alpha:alpha];
}

// The dark theme's tokens (tokens.css): the island is black in both themes, as the notch is.
static NSColor *foreground(void) { return hex(0xededf0, 1); }
static NSColor *secondary(void) { return hex(0xbdbec5, 1); }
static NSColor *tertiary(void) { return hex(0x9a9ca5, 1); }
static NSColor *accent(void) { return hex(0x5b9dff, 1); }
static NSColor *accentFill(void) { return hex(0x2f6fe0, 1); }
static NSColor *good(void) { return hex(0x5fd3a4, 1); }
static NSColor *warning(void) { return hex(0xefb95a, 1); }
static NSColor *bad(void) { return hex(0xff8078, 1); }

static NSColor *markColor(NSString *mark) {
	if ([mark isEqualToString:@"waiting"]) return warning();
	if ([mark isEqualToString:@"running"]) return accent();
	if ([mark isEqualToString:@"failed"]) return bad();
	if ([mark isEqualToString:@"done"]) return good();
	return secondary();
}

static NSFont *font(CGFloat size, NSFontWeight weight) { return [NSFont monospacedDigitSystemFontOfSize:size weight:weight]; }

static NSString *text(NSDictionary *from, NSString *key) {
	id value = from[key];
	return [value isKindOfClass:[NSString class]] ? value : @"";
}

static CGFloat real(NSDictionary *from, NSString *key) {
	id value = from[key];
	return [value isKindOfClass:[NSNumber class]] ? [value doubleValue] : 0;
}

static BOOL flag(NSDictionary *from, NSString *key) { return real(from, key) != 0; }

static BOOL reduceMotion(void) { return [[NSWorkspace sharedWorkspace] accessibilityDisplayShouldReduceMotion]; }

static void report(NSDictionary *event) {
	NSData *json = [NSJSONSerialization dataWithJSONObject:event options:0 error:NULL];
	NSString *string = [[[NSString alloc] initWithData:json encoding:NSUTF8StringEncoding] autorelease];
	lcxIslandEvent((char *)[string UTF8String]);
}

static NSNumber *screenID(NSScreen *screen) { return [screen deviceDescription][@"NSScreenNumber"]; }

// A queued draw may outlive a hot-unplug. AppKit moves an existing panel to
// a surviving screen on its own; never let that become a floating island.
static NSScreen *notchedScreen(NSDictionary *place) {
	if (real(place, @"notch") <= 0) return nil;
	if (@available(macOS 12.0, *)) {
		for (NSScreen *s in [NSScreen screens]) {
			if (![screenID(s) isEqual:place[@"screen"]]) continue;
			CGFloat left = NSWidth(s.auxiliaryTopLeftArea), right = NSWidth(s.auxiliaryTopRightArea);
			if (s.safeAreaInsets.top > 0 && left > 0 && right > 0 && NSWidth(s.frame) > left + right) return s;
		}
	}
	return nil;
}

#pragma mark - Layers

// One line of text on a fixed baseline: Latin and Chinese lines of one size stand level, which a
// CATextLayer does not give, since it takes the height of whichever font it fell back to.
@interface LCXIslandText : CALayer {
	CTLineRef _line;
	CGFloat _baseline;
}
@end

@implementation LCXIslandText
- (instancetype)initWithLine:(CTLineRef)line font:(NSFont *)lineFont {
	if ((self = [super init])) {
		_line = CFRetain(line);
		CGFloat height = ceil([lineFont ascender] - [lineFont descender]) + 4;
		_baseline = 2 - [lineFont descender];
		// Wider than its advance by a point on each side: an italic or a round letter reaches over it.
		self.bounds = CGRectMake(0, 0, ceil(CTLineGetTypographicBounds(line, NULL, NULL, NULL)) + 2, height);
		self.anchorPoint = CGPointMake(0, 0.5);
	}
	return self;
}
- (void)dealloc {
	if (_line) CFRelease(_line);
	[super dealloc];
}
- (void)drawInContext:(CGContextRef)context {
	if (!_line) return;
	CGContextTranslateCTM(context, 0, self.bounds.size.height);
	CGContextScaleCTM(context, 1, -1);
	CGContextSetTextMatrix(context, CGAffineTransformIdentity);
	CGContextSetTextPosition(context, 1, _baseline);
	CTLineDraw(_line, context);
}
@end

static NSAttributedString *styled(NSString *string, NSFont *stringFont, NSColor *color) {
	return [[[NSAttributedString alloc] initWithString:string attributes:@{
		(id)kCTFontAttributeName: stringFont,
		(id)kCTForegroundColorAttributeName: (id)[color CGColor],
	}] autorelease];
}

static CALayer *lineLayer(NSAttributedString *string, CGFloat width, CGFloat scale) {
	if ([string length] == 0 || width < 8) return nil;
	NSDictionary *attributes = [string attributesAtIndex:[string length] - 1 effectiveRange:NULL];
	CTLineRef line = CTLineCreateWithAttributedString((CFAttributedStringRef)string);
	if (CTLineGetTypographicBounds(line, NULL, NULL, NULL) > width) {
		CTLineRef dots = CTLineCreateWithAttributedString((CFAttributedStringRef)[[[NSAttributedString alloc] initWithString:@"…" attributes:attributes] autorelease]);
		CTLineRef cut = CTLineCreateTruncatedLine(line, width, kCTLineTruncationEnd, dots);
		CFRelease(dots);
		CFRelease(line);
		if (!cut) return nil;
		line = cut;
	}
	LCXIslandText *layer = [[[LCXIslandText alloc] initWithLine:line font:attributes[(id)kCTFontAttributeName]] autorelease];
	CFRelease(line);
	layer.contentsScale = scale;
	[layer setNeedsDisplay];
	return layer;
}

static CAShapeLayer *strokeLayer(CGPathRef path, NSColor *color, CGFloat width) {
	CAShapeLayer *layer = [CAShapeLayer layer];
	layer.path = path;
	layer.strokeColor = [color CGColor];
	layer.fillColor = NULL;
	layer.lineWidth = width;
	layer.lineCap = kCALineCapRound;
	layer.lineJoin = kCALineJoinRound;
	return layer;
}

// The running ring, as the window draws it (LumenIndicator.tsx): a light that runs round and fades out
// behind itself. The render server turns it, so it costs this process nothing. Every ring turns on the
// media clock itself: one that is drawn anew goes on where the last one was.
static CALayer *ringLayer(void) {
	const CGFloat radius = 5.6, width = 1.7, middle = kMark / 2;
	CALayer *ring = [CALayer layer];
	ring.bounds = CGRectMake(0, 0, kMark, kMark);
	CGPathRef circle = CGPathCreateWithEllipseInRect(CGRectMake(middle - radius, middle - radius, 2 * radius, 2 * radius), NULL);
	[ring addSublayer:strokeLayer(circle, [accent() colorWithAlphaComponent:0.2], width)];
	if (@available(macOS 10.14, *)) {
		CAGradientLayer *tail = [CAGradientLayer layer];
		tail.type = kCAGradientLayerConic;
		tail.frame = ring.bounds;
		tail.startPoint = CGPointMake(0.5, 0.5);
		tail.endPoint = CGPointMake(0.5, 0);
		NSColor *clear = [accent() colorWithAlphaComponent:0];
		tail.colors = @[(id)[clear CGColor], (id)[clear CGColor], (id)[[accent() colorWithAlphaComponent:0.4] CGColor], (id)[accent() CGColor]];
		tail.locations = @[@0, @(1.0 / 6), @(7.0 / 12), @1];
		tail.mask = strokeLayer(circle, [NSColor blackColor], width);
		[ring addSublayer:tail];
	}
	CGPathRelease(circle);
	CALayer *head = [CALayer layer];
	head.bounds = CGRectMake(0, 0, width, width);
	head.position = CGPointMake(middle, middle - radius);
	head.cornerRadius = width / 2;
	head.backgroundColor = [accent() CGColor];
	[ring addSublayer:head];
	if (!reduceMotion()) {
		CABasicAnimation *turn = [CABasicAnimation animationWithKeyPath:@"transform.rotation.z"];
		turn.fromValue = @0;
		turn.toValue = @(2 * M_PI);
		turn.duration = 1.2;
		turn.repeatCount = HUGE_VALF;
		turn.beginTime = 1;
		[ring addAnimation:turn forKey:@"turn"];
	}
	return ring;
}

static CALayer *dotLayer(CGFloat size, NSColor *color) {
	CALayer *dot = [CALayer layer];
	dot.bounds = CGRectMake(0, 0, size, size);
	dot.cornerRadius = size / 2;
	dot.backgroundColor = [color CGColor];
	return dot;
}

static CALayer *markLayer(NSString *mark) {
	if ([mark isEqualToString:@"running"]) return ringLayer();
	CALayer *layer = [CALayer layer];
	layer.bounds = CGRectMake(0, 0, kMark, kMark);
	NSColor *color = markColor(mark);
	if ([mark isEqualToString:@"waiting"]) {
		CALayer *halo = dotLayer(kMark, [color colorWithAlphaComponent:0.24]);
		halo.position = CGPointMake(kMark / 2, kMark / 2);
		CALayer *dot = dotLayer(7, color);
		dot.position = halo.position;
		[layer addSublayer:halo];
		[layer addSublayer:dot];
		return layer;
	}
	CGMutablePathRef path = CGPathCreateMutable();
	CGPathAddEllipseInRect(path, NULL, CGRectMake(1.4, 1.4, 11.2, 11.2));
	if ([mark isEqualToString:@"done"]) {
		CGPathMoveToPoint(path, NULL, 4.5, 7.2);
		CGPathAddLineToPoint(path, NULL, 6.3, 9);
		CGPathAddLineToPoint(path, NULL, 9.5, 5.3);
	} else if ([mark isEqualToString:@"failed"]) {
		CGPathMoveToPoint(path, NULL, 5.1, 5.1);
		CGPathAddLineToPoint(path, NULL, 8.9, 8.9);
		CGPathMoveToPoint(path, NULL, 8.9, 5.1);
		CGPathAddLineToPoint(path, NULL, 5.1, 8.9);
	} else {
		CGPathMoveToPoint(path, NULL, 4.8, 7);
		CGPathAddLineToPoint(path, NULL, 9.2, 7);
	}
	[layer addSublayer:strokeLayer(path, color, 1.4)];
	CGPathRelease(path);
	return layer;
}

#pragma mark - The view

// A part of the island that does something when it is clicked.
@interface LCXIslandTarget : NSObject
@property (nonatomic, retain) NSDictionary *event;
@property (nonatomic, assign) CGRect frame; // in the body's coordinates
@property (nonatomic, retain) CALayer *glow; // what the pointer lights up; nil for a row, which the highlight goes to
@property (nonatomic, assign) BOOL row;
@end

@implementation LCXIslandTarget
- (void)dealloc {
	[_event release];
	[_glow release];
	[super dealloc];
}
@end

// The same part for assistive technology.
@interface LCXIslandElement : NSAccessibilityElement
@property (nonatomic, retain) NSDictionary *event;
@end

@implementation LCXIslandElement
- (void)dealloc {
	[_event release];
	[super dealloc];
}
- (BOOL)accessibilityPerformPress {
	report(self.event);
	return YES;
}
@end

@interface LCXIslandView : NSView {
	CALayer *_root, *_body, *_leftEar, *_rightEar, *_highlight, *_content;
	NSMutableArray<LCXIslandTarget *> *_targets;
	LCXIslandTarget *_hovered, *_pressed;
	NSTrackingArea *_tracking;
	NSMutableArray *_tips;
	NSString *_mode, *_word, *_mark;
	NSSet<NSString *> *_rows;
	CGRect _shape; // the island in the view, as it will be once it has moved
	CGFloat _middle, _wing, _scale;
	BOOL _inside;
	NSUInteger _moves;
}
@end

@implementation LCXIslandView

- (instancetype)initWithFrame:(NSRect)frame {
	if ((self = [super initWithFrame:frame])) {
		_root = [[CALayer alloc] init];
		_root.geometryFlipped = YES;
		self.layer = _root;
		self.wantsLayer = YES;
		_targets = [[NSMutableArray alloc] init];
		_tips = [[NSMutableArray alloc] init];
		_body = [[CALayer alloc] init];
		_body.anchorPoint = CGPointMake(0.5, 0);
		_body.backgroundColor = [[NSColor blackColor] CGColor];
		_body.masksToBounds = YES;
		if (@available(macOS 10.15, *)) _body.cornerCurve = kCACornerCurveContinuous;
		_highlight = [[CALayer alloc] init];
		_highlight.backgroundColor = [[NSColor colorWithWhite:1 alpha:0.09] CGColor];
		_highlight.cornerRadius = 12;
		if (@available(macOS 10.15, *)) _highlight.cornerCurve = kCACornerCurveContinuous;
		_highlight.opacity = 0;
		[_body addSublayer:_highlight];
		_leftEar = [[self earOnSide:-1] retain];
		_rightEar = [[self earOnSide:1] retain];
		[_root addSublayer:_leftEar];
		[_root addSublayer:_rightEar];
		[_root addSublayer:_body];
	}
	return self;
}

- (void)dealloc {
	[_root release];
	[_body release];
	[_leftEar release];
	[_rightEar release];
	[_highlight release];
	[_content release];
	[_targets release];
	[_hovered release];
	[_pressed release];
	[_tracking release];
	[_tips release];
	[_mode release];
	[_word release];
	[_mark release];
	[_rows release];
	[super dealloc];
}

- (BOOL)isFlipped { return YES; }
- (BOOL)pointerInside { return _inside; }
- (BOOL)acceptsFirstMouse:(NSEvent *)event { return YES; }

// The curve by which the island leaves the screen's edge, beside its upper corner. It reaches a point
// under the body, so no light shows between them.
- (CALayer *)earOnSide:(CGFloat)side {
	CGMutablePathRef path = CGPathCreateMutable();
	CGPathMoveToPoint(path, NULL, side * kEar, 0);
	CGPathAddLineToPoint(path, NULL, -side, 0);
	CGPathAddLineToPoint(path, NULL, -side, kEar);
	CGPathAddLineToPoint(path, NULL, 0, kEar);
	CGPathAddQuadCurveToPoint(path, NULL, 0, 0, side * kEar, 0);
	CGPathCloseSubpath(path);
	CAShapeLayer *ear = [CAShapeLayer layer];
	ear.path = path;
	ear.fillColor = [[NSColor blackColor] CGColor];
	CGPathRelease(path);
	return ear;
}

#pragma mark Motion

// Moves the property by a spring on top of whatever still moves it, so a change of mind half way keeps
// its speed.
- (void)spring:(CALayer *)layer key:(NSString *)key by:(id)difference zero:(id)zero {
	CASpringAnimation *spring = [CASpringAnimation animationWithKeyPath:key];
	spring.additive = YES;
	spring.fromValue = difference;
	spring.toValue = zero;
	spring.mass = 1;
	spring.stiffness = kStiffness;
	spring.damping = kDamping;
	spring.duration = spring.settlingDuration;
	[layer addAnimation:spring forKey:[NSString stringWithFormat:@"%@-%lu", key, (unsigned long)++_moves]];
}

- (void)place:(CALayer *)layer at:(CGPoint)position moving:(BOOL)moving {
	CGPoint old = layer.position;
	layer.position = position;
	if (moving && !CGPointEqualToPoint(old, position)) {
		[self spring:layer key:@"position" by:[NSValue valueWithPoint:NSMakePoint(old.x - position.x, old.y - position.y)] zero:[NSValue valueWithPoint:NSZeroPoint]];
	}
}

// Gives the body its size. The body's own coordinates start at its upper middle, so what is drawn in it
// stays where it is while the edges move.
- (void)resize:(CGSize)size radius:(CGFloat)radius ears:(BOOL)ears moving:(BOOL)moving {
	CGRect old = _body.bounds, next = CGRectMake(-size.width / 2, 0, size.width, size.height);
	CGFloat oldRadius = _body.cornerRadius;
	_body.bounds = next;
	_body.cornerRadius = radius;
	if (moving && !CGRectEqualToRect(old, next)) {
		NSRect by = NSMakeRect(old.origin.x - next.origin.x, 0, old.size.width - next.size.width, old.size.height - next.size.height);
		[self spring:_body key:@"bounds" by:[NSValue valueWithRect:by] zero:[NSValue valueWithRect:NSZeroRect]];
	}
	if (moving && oldRadius != radius) [self spring:_body key:@"cornerRadius" by:@(oldRadius - radius) zero:@0];
	CGFloat reach = size.width / 2 - (ears ? 0 : kEar);
	[self place:_leftEar at:CGPointMake(_middle - reach, 0) moving:moving];
	[self place:_rightEar at:CGPointMake(_middle + reach, 0) moving:moving];
	_shape = CGRectMake(_middle - size.width / 2, 0, size.width, size.height);
}

- (void)fade:(CALayer *)layer from:(CGFloat)from to:(CGFloat)to over:(CFTimeInterval)seconds after:(CFTimeInterval)delay {
	layer.opacity = to;
	CABasicAnimation *fade = [CABasicAnimation animationWithKeyPath:@"opacity"];
	fade.fromValue = @(from);
	fade.toValue = @(to);
	fade.duration = seconds;
	fade.beginTime = delay > 0 ? CACurrentMediaTime() + delay : 0;
	fade.fillMode = kCAFillModeBackwards;
	fade.timingFunction = to > from ? [CAMediaTimingFunction functionWithControlPoints:0.16 :1 :0.3 :1] : [CAMediaTimingFunction functionWithControlPoints:0.4 :0 :1 :1];
	[layer addAnimation:fade forKey:@"fade"];
}

// Puts content in the place of what the body holds. A new mode comes in from just above while the old
// one goes; within a mode the new one simply takes over.
- (void)replaceContent:(CALayer *)content changed:(BOOL)changed {
	CALayer *old = _content;
	_content = [content retain];
	if (content) [_body addSublayer:content];
	if (!changed) {
		[old removeFromSuperlayer];
		[old release];
		return;
	}
	if (old) {
		[CATransaction begin];
		[CATransaction setCompletionBlock:^{
			[CATransaction begin];
			[CATransaction setDisableActions:YES];
			[old removeFromSuperlayer];
			[CATransaction commit];
		}];
		CALayer *seen = [old presentationLayer];
		[self fade:old from:seen ? seen.opacity : 1 to:0 over:0.1 after:0];
		[CATransaction commit];
		[old release];
	}
	if (!content) return;
	[self fade:content from:0 to:1 over:0.24 after:0.06];
	if (reduceMotion()) return;
	CABasicAnimation *settle = [CABasicAnimation animationWithKeyPath:@"transform.translation.y"];
	settle.fromValue = @(-6);
	settle.toValue = @0;
	settle.duration = 0.3;
	settle.beginTime = CACurrentMediaTime() + 0.06;
	settle.fillMode = kCAFillModeBackwards;
	settle.timingFunction = [CAMediaTimingFunction functionWithControlPoints:0.16 :1 :0.3 :1];
	[content addAnimation:settle forKey:@"settle"];
}

#pragma mark Drawing

- (CALayer *)put:(CALayer *)layer in:(CALayer *)parent x:(CGFloat)x y:(CGFloat)y {
	if (!layer) return nil;
	// On whole pixels, or text blurs.
	CGFloat top = round((y - layer.bounds.size.height / 2) * _scale) / _scale;
	CGFloat left = round(x * _scale) / _scale;
	layer.anchorPoint = CGPointMake(0, 0);
	layer.position = CGPointMake(left, top);
	[parent addSublayer:layer];
	return layer;
}

// The ring turns about its middle, so it keeps its anchor there.
- (void)putMark:(NSString *)mark in:(CALayer *)parent x:(CGFloat)x y:(CGFloat)y {
	CALayer *layer = markLayer(mark);
	layer.position = CGPointMake(x + kMark / 2, y);
	[parent addSublayer:layer];
}

- (CALayer *)line:(NSString *)string font:(NSFont *)lineFont color:(NSColor *)color width:(CGFloat)width {
	return lineLayer(styled(string, lineFont, color), width, _scale);
}

- (void)target:(NSDictionary *)event frame:(CGRect)frame glow:(CALayer *)glow row:(BOOL)row {
	LCXIslandTarget *target = [[[LCXIslandTarget alloc] init] autorelease];
	target.event = event;
	target.frame = frame;
	target.glow = glow;
	target.row = row;
	[_targets addObject:target];
}

- (NSRect)viewRect:(CGRect)frame { return NSMakeRect(frame.origin.x + _middle, frame.origin.y, frame.size.width, frame.size.height); }

- (LCXIslandElement *)element:(NSDictionary *)event label:(NSString *)label frame:(CGRect)frame {
	LCXIslandElement *element = [[[LCXIslandElement alloc] init] autorelease];
	element.event = event;
	[element setAccessibilityRole:NSAccessibilityButtonRole];
	[element setAccessibilityLabel:label];
	[element setAccessibilityParent:self];
	[element setAccessibilityFrame:[self.window convertRectToScreen:[self convertRect:[self viewRect:frame] toView:nil]]];
	return element;
}

- (void)brandIn:(CALayer *)content x:(CGFloat)x y:(CGFloat)y width:(CGFloat)width {
	CALayer *logo = [CALayer layer];
	logo.contents = (id)brandMark;
	logo.bounds = CGRectMake(0, 0, width, width * 163 / 188);
	[self put:logo in:content x:x y:y];
}

- (void)dividerIn:(CALayer *)content width:(CGFloat)width y:(CGFloat)y {
	CALayer *line = [CALayer layer];
	line.frame = CGRectMake(-width / 2 + kPadding, y, width - 2 * kPadding, 1 / _scale);
	line.backgroundColor = [[NSColor colorWithWhite:1 alpha:0.1] CGColor];
	[content addSublayer:line];
}

// The closed island: beside the notch both sides are as wide as the wider one needs, and they grow but
// do not shrink while the words change, so it does not twitch with every step.
- (CGSize)drawCompact:(NSDictionary *)compact place:(NSDictionary *)place in:(CALayer *)content {
	CGFloat band = real(place, @"band"), notch = real(place, @"notch"), y = band / 2;
	BOOL tight = flag(place, @"tight");
	NSString *mark = text(compact, @"mark"), *alert = text(compact, @"alert");
	CALayer *count = [self line:text(compact, @"count") font:font(12, NSFontWeightSemibold) color:foreground() width:40];
	NSString *word = tight ? @"" : text(compact, @"text");
	NSColor *wordColor = [mark isEqualToString:@"running"] ? secondary() : foreground();
	CALayer *right = nil;
	CGFloat dot = 0;
	if ([alert length]) {
		right = [self line:alert font:font(12, NSFontWeightSemibold) color:warning() width:40];
		dot = 7 + 4;
	} else {
		right = [self line:word font:font(12, NSFontWeightMedium) color:wordColor width:kWingMax - kPadding - 8];
	}
	CGFloat leftWidth = kMark + (count ? 4 + count.bounds.size.width : 0);
	CGFloat rightWidth = right ? dot + right.bounds.size.width : 0;
	BOOL sameMark = [_mode isEqualToString:@"compact"] && [_mark isEqualToString:mark];
	CGFloat wing = MAX(kWingMin, MAX(leftWidth, rightWidth) + kPadding + 8);
	if (sameMark && !tight) wing = MAX(wing, _wing);
	_wing = wing;
	CGFloat width = notch + 2 * wing, left = -width / 2 + kPadding, end = width / 2 - kPadding;
	[self putMark:mark in:content x:left y:y];
	[self put:count in:content x:left + kMark + 4 y:y];
	if (dot > 0) {
		CALayer *attention = dotLayer(7, warning());
		attention.position = CGPointMake(end - rightWidth + 3.5, y);
		[content addSublayer:attention];
	}
	[self put:right in:content x:end - right.bounds.size.width y:y];
	NSString *said = [alert length] ? alert : word;
	if (sameMark && ![said isEqualToString:_word]) [self fade:right from:0 to:1 over:0.18 after:0];
	[_word release];
	_word = [said copy];
	[_mark release];
	_mark = [mark copy];
	CGRect all = CGRectMake(-width / 2, 0, width, band);
	NSString *label = [NSString stringWithFormat:@"LumenCortex %@ %@", text(compact, @"count"), said];
	[self target:@{@"kind": @"click"} frame:all glow:nil row:NO];
	[self setAccessibilityChildren:@[[self element:@{@"kind": @"click"} label:label frame:all]]];
	return CGSizeMake(width, band);
}

// What a header may use on each side: all but the notch.
- (CGFloat)sideOf:(CGFloat)width place:(NSDictionary *)place {
	CGFloat notch = real(place, @"notch");
	return (width - notch) / 2 - 26;
}

- (CGSize)drawNotice:(NSDictionary *)row place:(NSDictionary *)place in:(CALayer *)content {
	CGFloat notch = real(place, @"notch"), header = real(place, @"band"), y = header / 2;
	CGFloat width = MAX(kNoticeWidth, notch + 2 * kHeaderSide), side = [self sideOf:width place:place];
	CGFloat left = -width / 2 + 18, end = width / 2 - 18;
	NSString *mark = text(row, @"mark");
	[self putMark:mark in:content x:left y:y];
	[self put:[self line:text(row, @"word") font:font(12, NSFontWeightMedium) color:markColor(mark) width:side - kMark - 6] in:content x:left + kMark + 6 y:y];
	CALayer *project = [self line:text(row, @"project") font:font(12, NSFontWeightRegular) color:tertiary() width:side];
	[self put:project in:content x:end - project.bounds.size.width y:y];
	[self put:[self line:text(row, @"title") font:font(14, NSFontWeightSemibold) color:foreground() width:width - 36] in:content x:left - 1 y:header + 13];
	NSColor *color = flag(row, @"bad") ? bad() : secondary();
	[self put:[self line:text(row, @"line") font:font(12, NSFontWeightRegular) color:color width:width - 36] in:content x:left - 1 y:header + 34];
	CGSize size = CGSizeMake(width, header + ([text(row, @"line") length] ? 56 : 36));
	CGRect all = CGRectMake(-width / 2, 0, size.width, size.height);
	NSString *label = [@[text(row, @"word"), text(row, @"title"), text(row, @"line"), text(row, @"project")] componentsJoinedByString:@", "];
	[self target:@{@"kind": @"click"} frame:all glow:nil row:NO];
	[self setAccessibilityChildren:@[[self element:@{@"kind": @"click"} label:label frame:all]]];
	return size;
}

// The new conversation button grows to the right. Other actions end at the given edge.
- (CGFloat)button:(NSString *)label event:(NSDictionary *)event primary:(BOOL)primary edge:(CGFloat)edge y:(CGFloat)y in:(CALayer *)content elements:(NSMutableArray *)elements {
	if ([label length] == 0) return edge;
	BOOL leading = [event[@"kind"] isEqual:@"new"], link = [event[@"kind"] isEqual:@"app"];
	NSColor *color = link ? secondary() : event ? (primary ? [NSColor whiteColor] : foreground()) : tertiary();
	CALayer *title = [self line:label font:font(12, primary && event ? NSFontWeightSemibold : NSFontWeightMedium) color:color width:link ? 148 : 120];
	CGFloat width = title.bounds.size.width + 2 * (event ? 11 : 4);
	CGRect frame = CGRectMake(leading ? edge : edge - width, y - kButtonHeight / 2, width, kButtonHeight);
	if (event) {
		CALayer *ground = [CALayer layer];
		ground.frame = frame;
		ground.cornerRadius = 8;
		if (!link) ground.backgroundColor = primary ? [accentFill() CGColor] : [[NSColor colorWithWhite:1 alpha:0.1] CGColor];
		CALayer *glow = [CALayer layer];
		glow.frame = ground.bounds;
		glow.cornerRadius = 8;
		glow.backgroundColor = [[NSColor colorWithWhite:1 alpha:primary ? 0.14 : 0.1] CGColor];
		glow.opacity = 0;
		if (@available(macOS 10.15, *)) ground.cornerCurve = glow.cornerCurve = kCACornerCurveContinuous;
		[ground addSublayer:glow];
		[content addSublayer:ground];
		[self target:event frame:frame glow:glow row:NO];
		[elements addObject:[self element:event label:label frame:frame]];
	}
	[self put:title in:content x:frame.origin.x + (event ? 11 : 4) y:y];
	return frame.origin.x;
}

// A ready package only links to Software Update. Installing still needs the window's confirmation.
- (void)updateBadge:(NSDictionary *)update right:(CGFloat)right y:(CGFloat)y in:(CALayer *)content hit:(CGRect)hit elements:(NSMutableArray *)elements {
	CALayer *title = [self line:text(update, @"badge") font:font(12, NSFontWeightSemibold) color:accent() width:110];
	CGFloat width = title.bounds.size.width + 30;
	CALayer *badge = [CALayer layer];
	badge.frame = CGRectMake(right - width, y - 12, width, 24);
	badge.cornerRadius = 12;
	badge.backgroundColor = [[accent() colorWithAlphaComponent:0.16] CGColor];
	[content addSublayer:badge];
	[self put:dotLayer(6, accent()) in:badge x:9 y:12];
	[self put:title in:badge x:20 y:12];
	NSDictionary *event = @{@"kind": @"update"};
	if (CGRectIsEmpty(hit)) hit = badge.frame;
	CALayer *glow = [CALayer layer];
	glow.frame = badge.bounds;
	glow.cornerRadius = 12;
	glow.backgroundColor = [[accent() colorWithAlphaComponent:0.18] CGColor];
	glow.opacity = 0;
	[badge addSublayer:glow];
	[self target:event frame:hit glow:glow row:NO];
	NSString *label = [@[text(update, @"badge"), text(update, @"title"), text(update, @"hint")] componentsJoinedByString:@", "];
	[elements addObject:[self element:event label:label frame:hit]];
}

- (CGSize)drawOpen:(NSDictionary *)view place:(NSDictionary *)place in:(CALayer *)content {
	NSDictionary *open = view[@"open"], *update = view[@"update"];
	BOOL hasRows = [open[@"rows"] count] > 0;
	CGFloat notch = real(place, @"notch"), header = real(place, @"band"), y = header / 2;
	CGFloat width = MAX(hasRows ? kOpenWidth : kIdleWidth, notch + 2 * (hasRows ? kHeaderSide : 126));
	CGFloat side = [self sideOf:width place:place], left = -width / 2, right = width / 2;
	NSMutableArray *elements = [NSMutableArray array];
	NSMutableSet<NSString *> *rows = [NSMutableSet set];
	CGFloat top = header;
	if (update && !hasRows) {
		top += 58;
		[self brandIn:content x:left + 17 y:y width:22];
		[self updateBadge:update right:right - 14 y:y in:content hit:CGRectMake(left, 0, width, top) elements:elements];
		[self put:[self line:text(update, @"title") font:font(14, NSFontWeightSemibold) color:foreground() width:width - 36] in:content x:left + 17 y:header + 15];
		[self put:[self line:text(update, @"hint") font:font(12.5, NSFontWeightRegular) color:secondary() width:width - 36] in:content x:left + 17 y:header + 36];
	} else {
		[self brandIn:content x:left + 14 y:y width:16];
		[self put:[self line:text(open, @"left") font:font(11.5, NSFontWeightSemibold) color:foreground() width:side - 18] in:content x:left + 35 y:y];
		CALayer *sum = [self line:text(open, @"right") font:font(12, NSFontWeightRegular) color:tertiary() width:side];
		[self put:sum in:content x:right - 17 - sum.bounds.size.width y:y];
		[self dividerIn:content width:width y:header];
	}
	if (!hasRows && !update) {
		NSString *idle = text(open, @"idle"), *hint = text(open, @"hint");
		[self brandIn:content x:-15 y:top + 32 width:30];
		CALayer *title = [self line:idle font:font(13, NSFontWeightSemibold) color:foreground() width:width - 36];
		CALayer *detail = [self line:hint font:font(12, NSFontWeightRegular) color:tertiary() width:width - 36];
		[self put:title in:content x:-title.bounds.size.width / 2 y:top + 61];
		[self put:detail in:content x:-detail.bounds.size.width / 2 y:top + 82];
		[elements addObject:[NSAccessibilityElement accessibilityElementWithRole:NSAccessibilityStaticTextRole
			frame:[self.window convertRectToScreen:[self convertRect:[self viewRect:CGRectMake(left, top, width, 106)] toView:nil]]
			label:[@[text(open, @"left"), idle, hint] componentsJoinedByString:@", "] parent:self]];
		top += 106;
	}
	for (NSDictionary *row in open[@"rows"]) {
		CGRect frame = CGRectMake(left + kRowInset, top, width - 2 * kRowInset, kRowHeight);
		CALayer *holder = [CALayer layer];
		// Keep row drawing and hit testing in body coordinates, with a real compositing extent.
		holder.bounds = frame;
		holder.frame = frame;
		[content addSublayer:holder];
		NSString *mark = text(row, @"mark"), *path = text(row, @"path"), *session = text(row, @"session");
		NSDictionary *event = @{@"kind": @"open", @"path": path, @"session": session};
		NSString *label = [@[text(row, @"title"), text(row, @"word"), text(row, @"line"), text(row, @"project"), text(row, @"time")] componentsJoinedByString:@", "];
		// The row goes first: a click looks from the last target back, so the buttons on it win.
		[self target:event frame:frame glow:nil row:YES];
		[elements addObject:[self element:event label:label frame:frame]];
		CGFloat middle = top + kRowHeight / 2, x = frame.origin.x + 10, end = CGRectGetMaxX(frame) - 10;
		[self putMark:mark in:holder x:x y:middle];
		x += kMark + 11;
		BOOL buttons = [text(row, @"view") length] > 0;
		if (buttons) {
			end = [self button:text(row, @"view") event:event primary:NO edge:end y:middle in:holder elements:elements];
			NSDictionary *approve = flag(row, @"busy") ? nil : @{@"kind": @"approve", @"path": path, @"session": session, @"gate": text(row, @"gate")};
			end = [self button:text(row, @"approve") event:approve primary:YES edge:end - 6 y:middle in:holder elements:elements] - 10;
		}
		CALayer *time = [self line:text(row, @"time") font:font(11, NSFontWeightRegular) color:tertiary() width:70];
		[self put:time in:holder x:end - time.bounds.size.width y:middle - 9];
		CGFloat room = end - x - (time ? time.bounds.size.width + 10 : 0);
		[self put:[self line:text(row, @"title") font:font(13, NSFontWeightMedium) color:foreground() width:room] in:holder x:x y:middle - 9];
		NSMutableAttributedString *detail = [[[NSMutableAttributedString alloc] init] autorelease];
		[detail appendAttributedString:styled(text(row, @"line"), font(12, NSFontWeightRegular), flag(row, @"bad") ? bad() : secondary())];
		CALayer *project = [self line:text(row, @"project") font:font(12, NSFontWeightRegular) color:tertiary() width:(end - x) * 0.45];
		[self put:project in:holder x:x y:middle + 9];
		CGFloat after = x + project.bounds.size.width + 6;
		[self put:lineLayer(detail, end - after, _scale) in:holder x:after y:middle + 9];
		NSString *key = [NSString stringWithFormat:@"%@\n%@", path, session];
		[rows addObject:key];
		if ([_mode isEqualToString:@"open"] && ![_rows containsObject:key]) [self fade:holder from:0 to:1 over:0.24 after:0];
		if ([text(row, @"detail") length]) {
			[_tips addObject:text(row, @"detail")];
			[self addToolTipRect:[self viewRect:frame] owner:[_tips lastObject] userData:NULL];
		}
		top += kRowHeight;
	}
	[_rows release];
	_rows = [rows copy];
	CALayer *more = [self line:text(open, @"more") font:font(11, NSFontWeightRegular) color:tertiary() width:width - 40];
	if (more) {
		[self put:more in:content x:left + kRowInset + 10 + kMark + 11 y:top + kMoreHeight / 2];
		top += kMoreHeight;
	}
	if (open) {
		[self dividerIn:content width:width y:top];
		CGFloat middle = top + kFooterHeight / 2;
		[self button:[@"+ " stringByAppendingString:text(open, @"newChat")] event:@{@"kind": @"new"} primary:NO edge:left + kPadding y:middle in:content elements:elements];
		if (update && hasRows) [self updateBadge:update right:44 y:middle in:content hit:CGRectZero elements:elements];
		[self button:[text(open, @"openApp") stringByAppendingString:@" ↗"] event:@{@"kind": @"app"} primary:NO edge:right - 5 y:middle in:content elements:elements];
		top += kFooterHeight;
	}
	[self setAccessibilityChildren:elements];
	return CGSizeMake(width, top);
}

// Shows the view on its place. fresh says that nothing was on screen there before.
- (void)draw:(NSDictionary *)view fresh:(BOOL)fresh middle:(CGFloat)middle scale:(CGFloat)scale {
	NSDictionary *place = view[@"place"];
	NSString *mode = text(view, @"mode");
	CGFloat band = real(place, @"band"), notch = real(place, @"notch");
	BOOL still = reduceMotion(), changed = fresh || ![mode isEqualToString:_mode];
	_middle = middle;
	_scale = scale;
	[CATransaction begin];
	[CATransaction setDisableActions:YES];
	if (fresh) {
		_wing = 0;
		_body.position = CGPointMake(middle, 0);
		_body.maskedCorners = kCALayerMinXMaxYCorner | kCALayerMaxXMaxYCorner;
		[self resize:CGSizeMake(notch, band) radius:MIN(12, band / 3) ears:NO moving:NO];
		if (still) [self fade:_root from:0 to:1 over:0.18 after:0];
	}
	[_targets removeAllObjects];
	[self removeAllToolTips];
	[_tips removeAllObjects];
	CALayer *content = [CALayer layer];
	CGSize size;
	CGFloat radius = 22;
	if ([mode isEqualToString:@"open"] || [mode isEqualToString:@"update"]) {
		size = [self drawOpen:view place:place in:content];
	} else if ([mode isEqualToString:@"notice"]) {
		size = [self drawNotice:view[@"notice"] place:place in:content];
	} else {
		size = [self drawCompact:view[@"compact"] place:place in:content];
		radius = MIN(12, band / 3);
	}
	[_mode release];
	_mode = [mode copy];
	content.anchorPoint = CGPointMake(0.5, 0);
	content.bounds = CGRectMake(-size.width / 2, 0, size.width, size.height);
	[self replaceContent:content changed:changed];
	[self resize:size radius:radius ears:YES moving:!still];
	if (still && changed && !fresh) [self fade:_body from:0.4 to:1 over:0.18 after:0];
	[self follow];
	[CATransaction commit];
}

// Draws the island back into the notch and calls done when it is gone.
- (void)leaveFrom:(NSDictionary *)place done:(void (^)(void))done {
	CGFloat band = real(place, @"band"), notch = real(place, @"notch");
	BOOL still = reduceMotion();
	[CATransaction begin];
	[CATransaction setDisableActions:YES];
	[CATransaction setCompletionBlock:done];
	[_targets removeAllObjects];
	[self removeAllToolTips];
	[self setAccessibilityChildren:@[]];
	[self replaceContent:nil changed:YES];
	if (!still) [self resize:CGSizeMake(notch, band) radius:MIN(12, band / 3) ears:NO moving:YES];
	else [self fade:_root from:_root.opacity to:0 over:0.16 after:0];
	_shape = CGRectZero;
	[_mode release];
	_mode = nil;
	[self follow];
	[CATransaction commit];
}

// Forgets what is drawn. Nothing moves in a panel that is off the screen.
- (void)clear {
	[CATransaction begin];
	[CATransaction setDisableActions:YES];
	for (CALayer *layer in @[_root, _body, _leftEar, _rightEar, _highlight]) [layer removeAllAnimations];
	for (CALayer *layer in [[_body.sublayers copy] autorelease]) {
		if (layer != _highlight) [layer removeFromSuperlayer];
	}
	[_content release];
	_content = nil;
	_root.opacity = 1;
	_highlight.opacity = 0;
	[_pressed release];
	_pressed = nil;
	[_targets removeAllObjects];
	[self removeAllToolTips];
	[self setAccessibilityChildren:@[]];
	[_mode release];
	_mode = nil;
	_shape = CGRectZero;
	[self follow];
	[CATransaction commit];
}

#pragma mark The pointer

// Brings the tracking area and what lies under the pointer up to date with what was drawn.
- (void)follow {
	if (_tracking) {
		[self removeTrackingArea:_tracking];
		[_tracking release];
		_tracking = nil;
	}
	[_hovered release];
	_hovered = nil;
	if (!CGRectIsEmpty(_shape)) {
		_tracking = [[NSTrackingArea alloc] initWithRect:NSRectFromCGRect(CGRectInset(_shape, -1, -1))
		                                         options:NSTrackingMouseEnteredAndExited | NSTrackingMouseMoved | NSTrackingActiveAlways
		                                           owner:self
		                                        userInfo:nil];
		[self addTrackingArea:_tracking];
	}
	[self pointerMoved:NO];
}

- (LCXIslandTarget *)targetAt:(CGPoint)point {
	for (LCXIslandTarget *target in [_targets reverseObjectEnumerator]) {
		if (CGRectContainsPoint(target.frame, point)) return target;
	}
	return nil;
}

- (CGPoint)pointer {
	NSPoint point = [self convertPoint:[self.window mouseLocationOutsideOfEventStream] fromView:nil];
	return NSPointToCGPoint(point);
}

- (void)pointerMoved:(BOOL)moving {
	CGPoint point = [self pointer];
	// The topmost row of pixels is reported a point outside the display.
	BOOL inside = !CGRectIsEmpty(_shape) && CGRectContainsPoint(CGRectInset(_shape, -1, -1), point);
	LCXIslandTarget *target = inside ? [self targetAt:CGPointMake(point.x - _middle, point.y)] : nil;
	if (target != _hovered) {
		[CATransaction begin];
		[CATransaction setDisableActions:YES];
		if (_hovered.glow) [self fade:_hovered.glow from:_hovered.glow.opacity to:0 over:0.12 after:0];
		[_hovered release];
		_hovered = [target retain];
		if (target.glow) {
			if (moving) [self fade:target.glow from:0 to:1 over:0.12 after:0];
			else target.glow.opacity = 1;
		}
		[CATransaction commit];
	}
	[self highlight:target moving:moving];
	if (inside == _inside) return;
	_inside = inside;
	report(@{@"kind": @"pointer", @"on": @(inside)});
}

// One highlight goes from row to row. A button keeps its row's.
- (void)highlight:(LCXIslandTarget *)target moving:(BOOL)moving {
	CGRect frame = CGRectNull;
	if (target) {
		for (LCXIslandTarget *row in _targets) {
			if (row.row && CGRectContainsRect(row.frame, target.frame)) frame = row.frame;
		}
	}
	[CATransaction begin];
	[CATransaction setDisableActions:YES];
	BOOL shown = _highlight.opacity > 0;
	if (CGRectIsNull(frame)) {
		if (shown) [self fade:_highlight from:1 to:0 over:0.12 after:0];
	} else if (!shown) {
		_highlight.frame = frame;
		[self fade:_highlight from:0 to:1 over:0.12 after:0];
	} else if (!CGRectEqualToRect(_highlight.frame, frame)) {
		CGPoint old = _highlight.position;
		_highlight.frame = frame;
		CGPoint next = _highlight.position;
		_highlight.position = old;
		[self place:_highlight at:next moving:moving && !reduceMotion()];
	}
	[CATransaction commit];
}

- (void)mouseEntered:(NSEvent *)event { [self pointerMoved:YES]; }
- (void)mouseExited:(NSEvent *)event { [self pointerMoved:YES]; }
- (void)mouseMoved:(NSEvent *)event { [self pointerMoved:YES]; }
- (void)mouseDragged:(NSEvent *)event { [self pointerMoved:YES]; }

- (void)mouseDown:(NSEvent *)event {
	[self pointerMoved:YES];
	[_pressed release];
	_pressed = [_hovered retain];
}

// A press counts where it began: what is drawn anew meanwhile is the same target when it does the same.
- (void)mouseUp:(NSEvent *)event {
	[self pointerMoved:YES];
	LCXIslandTarget *pressed = [_pressed autorelease];
	_pressed = nil;
	if (pressed && _hovered && [pressed.event isEqual:_hovered.event]) report(pressed.event);
}

@end

#pragma mark - The panel

@interface LCXIslandPanel : NSPanel
@end

@implementation LCXIslandPanel
- (BOOL)canBecomeKeyWindow { return NO; }
- (BOOL)canBecomeMainWindow { return NO; }
// AppKit would move it below the menu bar.
- (NSRect)constrainFrameRect:(NSRect)frame toScreen:(NSScreen *)screen { return frame; }
@end

@interface LCXIsland : NSObject {
	LCXIslandPanel *_panel;
	LCXIslandView *_view;
	NSDictionary *_place;
	NSData *_shown;
	NSUInteger _turn; // counts what was shown, so a panel that comes back is not ordered out by its last exit
	BOOL _front, _locked, _dark, _away, _reported, _asleep;
	id _idleMonitor;
	NSRect _idleZone;
	BOOL _overIdle;
}
@end

@implementation LCXIsland

- (void)start {
	NSNotificationCenter *center = [NSNotificationCenter defaultCenter];
	for (NSNotificationName name in @[NSApplicationDidBecomeActiveNotification, NSApplicationDidResignActiveNotification,
	         NSApplicationDidHideNotification, NSApplicationDidUnhideNotification,
	         NSWindowDidMiniaturizeNotification, NSWindowDidDeminiaturizeNotification]) {
		[center addObserver:self selector:@selector(frontChanged:) name:name object:nil];
	}
	[center addObserver:self selector:@selector(deskChanged:) name:NSApplicationDidChangeScreenParametersNotification object:nil];
	NSNotificationCenter *workspace = [[NSWorkspace sharedWorkspace] notificationCenter];
	for (NSNotificationName name in @[NSWorkspaceDidActivateApplicationNotification, NSWorkspaceActiveSpaceDidChangeNotification]) {
		[workspace addObserver:self selector:@selector(deskChanged:) name:name object:nil];
	}
	for (NSNotificationName name in @[NSWorkspaceScreensDidSleepNotification, NSWorkspaceScreensDidWakeNotification,
	         NSWorkspaceSessionDidResignActiveNotification, NSWorkspaceSessionDidBecomeActiveNotification]) {
		[workspace addObserver:self selector:@selector(sessionChanged:) name:name object:nil];
	}
	[workspace addObserver:self selector:@selector(motionChanged:) name:NSWorkspaceAccessibilityDisplayOptionsDidChangeNotification object:nil];
	NSDistributedNotificationCenter *distributed = [NSDistributedNotificationCenter defaultCenter];
	for (NSNotificationName name in @[@"com.apple.screenIsLocked", @"com.apple.screenIsUnlocked"]) {
		[distributed addObserver:self selector:@selector(sessionChanged:) name:name object:nil suspensionBehavior:NSNotificationSuspensionBehaviorDeliverImmediately];
	}
	NSDictionary *session = [(NSDictionary *)CGSessionCopyCurrentDictionary() autorelease];
	_locked = [session[@"CGSSessionScreenIsLocked"] boolValue];
	_dark = CGDisplayIsAsleep(CGMainDisplayID());
	[self look];
	[self reportSession];
	[self reportFront];
}

- (void)stop {
	[self watchIdle:nil];
	[[NSNotificationCenter defaultCenter] removeObserver:self];
	[[[NSWorkspace sharedWorkspace] notificationCenter] removeObserver:self];
	[[NSDistributedNotificationCenter defaultCenter] removeObserver:self];
	_turn++;
	[_view clear];
	[_panel orderOut:nil];
	[_panel setContentView:nil];
	[_panel close];
	[_panel release];
	_panel = nil;
	[_view release];
	_view = nil;
}

- (void)dealloc {
	[_place release];
	[_shown release];
	[super dealloc];
}

#pragma mark What the desk looks like

- (void)frontChanged:(NSNotification *)note { [self reportFront]; }

- (void)deskChanged:(NSNotification *)note {
	if ([_panel isVisible] && !notchedScreen(_place)) {
		_turn++;
		[_panel orderOut:nil];
		[_view clear];
	}
	[self look];
}

- (void)motionChanged:(NSNotification *)note {
	if (_shown && [_panel isVisible]) [self show:[[_shown retain] autorelease]];
}

- (void)sessionChanged:(NSNotification *)note {
	NSString *name = [note name];
	if ([name isEqualToString:@"com.apple.screenIsLocked"]) _locked = YES;
	else if ([name isEqualToString:@"com.apple.screenIsUnlocked"]) _locked = NO;
	else if ([name isEqualToString:NSWorkspaceScreensDidSleepNotification]) _dark = YES;
	else if ([name isEqualToString:NSWorkspaceScreensDidWakeNotification]) _dark = NO;
	else if ([name isEqualToString:NSWorkspaceSessionDidResignActiveNotification]) _away = YES;
	else if ([name isEqualToString:NSWorkspaceSessionDidBecomeActiveNotification]) _away = NO;
	[self reportSession];
	if (!_asleep) [self look];
}

- (void)reportSession {
	_asleep = _locked || _dark || _away;
	if (_asleep) [self watchIdle:nil];
	report(@{@"kind": @"asleep", @"on": @(_asleep)});
}

// The app is in front when it is active and its window can be seen: with the window in the Dock the
// island is all there is.
- (void)reportFront {
	BOOL front = NO;
	if ([NSApp isActive]) {
		for (NSWindow *window in [NSApp windows]) {
			if ([window canBecomeMainWindow] && [window isVisible] && ![window isMiniaturized]) front = YES;
		}
	}
	if (_reported && front == _front) return;
	_reported = YES;
	_front = front;
	if (_front) [self watchIdle:nil];
	report(@{@"kind": @"front", @"on": @(front)});
}

- (void)look {
	NSArray<NSScreen *> *screens = [NSScreen screens];
	if ([screens count] == 0) {
		report(@{@"kind": @"desk", @"desk": @{@"screens": @[]}});
		return;
	}
	CGFloat primary = NSMaxY([screens[0] frame]);
	pid_t front = [[[NSWorkspace sharedWorkspace] frontmostApplication] processIdentifier];
	NSArray *windows = [(NSArray *)CGWindowListCopyWindowInfo(kCGWindowListOptionOnScreenOnly | kCGWindowListExcludeDesktopElements, kCGNullWindowID) autorelease];
	NSRect frontFrame = NSZeroRect;
	NSMutableArray<NSValue *> *items = [NSMutableArray array];
	for (NSDictionary *window in windows) {
		CGRect bounds;
		if (!CGRectMakeWithDictionaryRepresentation((CFDictionaryRef)window[(id)kCGWindowBounds], &bounds)) continue;
		NSRect frame = NSMakeRect(bounds.origin.x, primary - CGRectGetMaxY(bounds), bounds.size.width, bounds.size.height);
		int layer = [window[(id)kCGWindowLayer] intValue];
		if (layer == CGWindowLevelForKey(kCGStatusWindowLevelKey)) [items addObject:[NSValue valueWithRect:frame]];
		// Windows come front to back; a tooltip-sized one is not what the user works in.
		if (layer == 0 && NSIsEmptyRect(frontFrame) && [window[(id)kCGWindowOwnerPID] intValue] == front && frame.size.width > 100 && frame.size.height > 100) frontFrame = frame;
	}
	NSPoint pointer = [NSEvent mouseLocation];
	NSMutableArray *out = [NSMutableArray array];
	NSNumber *frontScreen = @0, *pointerScreen = @0;
	CGFloat most = 0;
	for (NSScreen *screen in screens) {
		NSRect frame = [screen frame];
		CGFloat safe = 0, left = 0, right = 0, status = 0;
		if (@available(macOS 12.0, *)) {
			safe = [screen safeAreaInsets].top;
			left = NSWidth([screen auxiliaryTopLeftArea]);
			right = NSWidth([screen auxiliaryTopRightArea]);
		}
		for (NSValue *item in items) {
			NSRect rect = [item rectValue];
			if (NSMidX(rect) <= NSMidX(frame) || !NSPointInRect(NSMakePoint(NSMidX(rect), NSMidY(rect)), frame)) continue;
			if (status == 0 || NSMinX(rect) < status) status = NSMinX(rect);
		}
		[out addObject:@{
			@"id": screenID(screen), @"x": @(NSMinX(frame)), @"y": @(NSMinY(frame)), @"w": @(NSWidth(frame)), @"h": @(NSHeight(frame)),
			@"safe": @(safe), @"left": @(left), @"right": @(right), @"status": @(status),
		}];
		NSRect shared = NSIntersectionRect(frame, frontFrame);
		if (NSWidth(shared) * NSHeight(shared) > most) {
			most = NSWidth(shared) * NSHeight(shared);
			frontScreen = screenID(screen);
		}
		if (NSMouseInRect(pointer, frame, NO)) pointerScreen = screenID(screen);
	}
	report(@{@"kind": @"desk", @"desk": @{@"screens": out, @"front": frontScreen, @"pointer": pointerScreen}});
}

#pragma mark What is shown

- (void)makePanel {
	_panel = [[LCXIslandPanel alloc] initWithContentRect:NSMakeRect(0, 0, 100, 100)
	                                           styleMask:NSWindowStyleMaskBorderless | NSWindowStyleMaskNonactivatingPanel
	                                             backing:NSBackingStoreBuffered
	                                               defer:YES];
	_panel.releasedWhenClosed = NO;
	_panel.opaque = NO;
	_panel.backgroundColor = [NSColor clearColor];
	_panel.hasShadow = NO;
	_panel.level = NSStatusWindowLevel + 2;
	_panel.collectionBehavior = NSWindowCollectionBehaviorCanJoinAllSpaces | NSWindowCollectionBehaviorStationary | NSWindowCollectionBehaviorFullScreenAuxiliary | NSWindowCollectionBehaviorIgnoresCycle;
	_panel.hidesOnDeactivate = NO;
	_panel.canHide = NO; // Hiding the app is one of the times the island is for.
	_panel.movable = NO;
	_panel.excludedFromWindowsMenu = YES;
	_panel.animationBehavior = NSWindowAnimationBehaviorNone;
	_panel.allowsToolTipsWhenApplicationIsInactive = YES;
	_panel.acceptsMouseMovedEvents = YES;
	[_panel setAccessibilityLabel:@"LumenCortex"];
	_view = [[LCXIslandView alloc] initWithFrame:NSMakeRect(0, 0, 100, 100)];
	_panel.contentView = _view;
}

// While idle there is no window to receive mouseEntered. Observe movement only, never clicks or keys,
// and only report crossings of the physical camera cutout to Go.
- (void)idlePointerMoved {
	BOOL inside = NSMouseInRect([NSEvent mouseLocation], _idleZone, NO);
	if (_overIdle == inside) return;
	_overIdle = inside;
	report(@{@"kind": @"pointer", @"on": @(inside)});
}

- (void)watchIdle:(NSDictionary *)place {
	if (_idleMonitor) {
		[NSEvent removeMonitor:_idleMonitor];
		_idleMonitor = nil;
	}
	// Keep the previous crossing until the replacement zone or the drawn view
	// has sampled the pointer. Re-arming the same zone must not restart dwell.
	if (!place || _front || _asleep || !notchedScreen(place)) {
		BOOL overIdle = _overIdle;
		_overIdle = NO;
		if (overIdle && (_front || _asleep || ![_view pointerInside])) report(@{@"kind": @"pointer", @"on": @NO});
		return;
	}
	CGFloat width = real(place, @"notch"), band = real(place, @"band");
	_idleZone = NSMakeRect(real(place, @"x") - width / 2, real(place, @"top") - band, width, band + 1);
	_idleMonitor = [NSEvent addGlobalMonitorForEventsMatchingMask:NSEventMaskMouseMoved handler:^(NSEvent *event) {
		[self idlePointerMoved];
	}];
	[self idlePointerMoved];
}

- (void)show:(NSData *)json {
	NSDictionary *view = [NSJSONSerialization JSONObjectWithData:json options:0 error:NULL];
	if (![view isKindOfClass:[NSDictionary class]]) return;
	NSUInteger turn = ++_turn;
	NSDictionary *place = view[@"place"];
	if ([text(view, @"mode") length] == 0 || !place) {
		if (json != _shown) {
			[_shown release];
			_shown = nil;
		}
		if (![_panel isVisible]) {
			[self watchIdle:place];
			return;
		}
		if (!place || flag(view, @"still") || !notchedScreen(_place)) {
			[_panel orderOut:nil];
			[_view clear];
		} else {
			[_view leaveFrom:_place done:^{
				if (turn != self->_turn) return;
				[self->_panel orderOut:nil];
				[self->_view clear];
				[self watchIdle:place];
			}];
		}
		[self watchIdle:nil];
		return;
	}
	NSScreen *screen = notchedScreen(place);
	if (!screen) {
		[_panel orderOut:nil];
		[_view clear];
		[self watchIdle:nil];
		return;
	}
	if (!_panel) [self makePanel];
	// Dismissal clears _shown before ordering out. A new draw must cancel its fade as well.
	BOOL fresh = !_shown || ![_panel isVisible] || ![place isEqual:_place];
	if (json != _shown) {
		[_shown release];
		_shown = [json retain];
	}
	if (fresh) {
		[_view clear];
		CGFloat width = ceil(MAX(kOpenWidth, real(place, @"notch") + 2 * kHeaderSide) / 2) * 2 + 4 * kEar;
		NSRect frame = NSMakeRect(floor(real(place, @"x") - width / 2), real(place, @"top") - kCanvasHeight, width, kCanvasHeight);
		[_panel setFrame:frame display:NO];
		[_place release];
		_place = [place retain];
		[_panel orderFrontRegardless];
	}
	[_view draw:view fresh:fresh middle:real(place, @"x") - NSMinX([_panel frame]) scale:[screen backingScaleFactor]];
	// The pointer can leave between the dwell timer firing and this main-thread draw.
	[self watchIdle:nil];
}

@end

#pragma mark - Calls from Go

static LCXIsland *island; // only touched on the main thread

void lcxIslandStart(const void *brand, size_t length) {
	// Copy before returning to Go. Rasterize the bundled vector once, on the main thread.
	NSData *data = [[NSData alloc] initWithBytes:brand length:length];
	dispatch_async(dispatch_get_main_queue(), ^{
		if (island) return;
		NSImage *logo = [[[NSImage alloc] initWithData:data] autorelease];
		brandMark = CGImageRetain([logo CGImageForProposedRect:NULL context:nil hints:nil]);
		island = [[LCXIsland alloc] init];
		[island start];
	});
	[data release];
}

void lcxIslandLook(void) {
	dispatch_async(dispatch_get_main_queue(), ^{ [island look]; });
}

void lcxIslandShow(const char *view) {
	@autoreleasepool {
		NSData *json = [NSData dataWithBytes:view length:strlen(view)];
		dispatch_async(dispatch_get_main_queue(), ^{ [island show:json]; });
	}
}

static void stopIsland(void) {
	[island stop];
	[island release];
	island = nil;
	CGImageRelease(brandMark);
	brandMark = NULL;
}

void lcxIslandStop(void) {
	// An app that quits may block the main thread next, so there the panel goes at once. The queued call
	// comes after a start that is still waiting.
	if ([NSThread isMainThread]) stopIsland();
	dispatch_async(dispatch_get_main_queue(), ^{ stopIsland(); });
}
