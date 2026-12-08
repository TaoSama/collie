import WidgetKit
import SwiftUI

@main
struct DuomuWidgetsBundle: WidgetBundle {
    var body: some Widget {
        MailboxWidget()
        DuomuLiveActivityWidget()
    }
}
