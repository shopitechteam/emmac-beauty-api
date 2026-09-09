import type { Request, Response } from 'express';
import { sendNoContent, sendPaginated, sendSuccess } from '@utils/api-response';
import { newsletterService } from './newsletter.service';
import type {
  ListSubscribersQuery,
  SubscribeInput,
  UnsubscribeInput,
} from './newsletter.schema';

export class NewsletterController {
  subscribe = async (req: Request, res: Response): Promise<Response> => {
    const subscriber = await newsletterService.subscribe(req.body as SubscribeInput);
    // Only the confirmation, not the row: the response must not reveal when
    // someone was first added or where from.
    return sendSuccess(res, { email: subscriber.email, subscribed: true }, 201);
  };

  unsubscribe = async (req: Request, res: Response): Promise<Response> => {
    await newsletterService.unsubscribe((req.body as UnsubscribeInput).email);
    // Always the same answer, whether or not the address was on the list.
    return sendSuccess(res, { unsubscribed: true });
  };

  // ── Admin ────────────────────────────────────────────────────────────────

  list = async (req: Request, res: Response): Promise<Response> => {
    const query = req.query as unknown as ListSubscribersQuery;
    const { data, meta } = await newsletterService.list(query);
    return sendPaginated(res, data, meta);
  };

  stats = async (_req: Request, res: Response): Promise<Response> => {
    return sendSuccess(res, await newsletterService.stats());
  };

  remove = async (req: Request, res: Response): Promise<Response> => {
    await newsletterService.remove(req.params.id as string);
    return sendNoContent(res);
  };
}

export const newsletterController = new NewsletterController();
