// Invite message with copy buttons and WhatsApp / Viber links (Family page and the first-run guide).
import { Button, Modal, showToast } from '../../design'
import { useI18n } from '../../i18n'
import { inviteLink, viberHref, whatsappHref } from './model'

async function copyText(text: string): Promise<boolean> {
  try {
    await navigator.clipboard.writeText(text)
    return true
  } catch {
    return false
  }
}

export function ShareModal({ email, onClose }: { email: string | null; onClose: () => void }) {
  const { t } = useI18n()
  const f = t.family
  const link = inviteLink(window.location.origin)
  const message = email ? f.message(link, email) : ''
  const copy = async (text: string) => {
    showToast({ message: (await copyText(text)) ? f.copied : t.common.error })
  }
  return (
    <Modal
      open={!!email}
      onClose={onClose}
      title={email ? f.shareTitle(email) : ''}
      description={f.shareSub}
      footer={
        <Button variant="primary" onClick={onClose}>
          {f.done}
        </Button>
      }
    >
      <ShareBody message={message} link={link} onCopy={copy} />
    </Modal>
  )
}

export function ShareBody({ message, link, onCopy }: { message: string; link: string; onCopy?: (text: string) => void }) {
  const { t } = useI18n()
  const f = t.family
  const copy = onCopy ?? ((text: string) => void copyText(text).then((ok) => showToast({ message: ok ? f.copied : t.common.error })))
  return (
    <div className="fam-share">
      <p className="fam-share__msg">{message}</p>
      <div className="fam-share__actions">
        <Button icon="copy" onClick={() => copy(message)}>
          {f.copyMessage}
        </Button>
        <Button icon="link" onClick={() => copy(link)}>
          {f.copyLink}
        </Button>
        <a className="ui-btn ui-btn--ghost fam-share__app" href={whatsappHref(message)} target="_blank" rel="noopener noreferrer">
          {f.whatsapp}
        </a>
        <a className="ui-btn ui-btn--ghost fam-share__app" href={viberHref(message)}>
          {f.viber}
        </a>
      </div>
    </div>
  )
}

